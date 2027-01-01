package cmd

import (
	"fmt"
	"io"

	"github.com/AnuragRaut08/dataquarry/internal/diagnose"
	"github.com/AnuragRaut08/dataquarry/internal/parquet"
	"github.com/AnuragRaut08/dataquarry/internal/summary"
	"github.com/spf13/cobra"
)

var diagnoseCmd = &cobra.Command{
	Use:   "diagnose <file.parquet>",
	Short: "Analyze a dataset for storage issues",
	Long: `Analyze a dataset and report structured storage findings.

DataQuarry's diagnostic engine identifies inefficient storage
patterns and provides evidence-backed recommendations without
modifying the underlying dataset.`,
	Args: requireExactlyOneInput,
	RunE: runDiagnose,
}

func init() {
	rootCmd.AddCommand(diagnoseCmd)
}

func runDiagnose(cmd *cobra.Command, args []string) error {
	metadata, err := parquet.ReadMetadata(args[0])
	if err != nil {
		return fmt.Errorf("diagnose %q: %w", args[0], err)
	}

	dataset, err := summary.NewSummary(
		"parquet",
		metadata.NumRows,
		metadata.NumRowGroups,
		metadata.Columns,
	)

	if err != nil {
		return fmt.Errorf("diagnose %q: %w", args[0], err)
	}

	findings := diagnose.HighNullRatioFindings(
		metadata.NumRows,
		metadata.Columns,
	)
	findings = append(
		findings,
		diagnose.SmallRowGroupFindings(dataset)...,
	)

	findings = append(
		findings,
		diagnose.SmallRowGroupRowFindings(metadata.RowGroupRowCounts)...,
	)

	out := cmd.OutOrStdout()
	if len(findings) == 0 {
		_, err := fmt.Fprintln(out, "No diagnostic findings.")
		return err
	}

	if _, err := fmt.Fprintln(out, "Diagnostic Results"); err != nil {
		return err
	}

	for i, finding := range findings {
		if err := writeFinding(out, i+1, finding); err != nil {
			return err
		}
		if i < len(findings)-1 {
			if _, err := fmt.Fprintln(out); err != nil {
				return err
			}
		}
	}

	return nil
}

func writeFinding(out io.Writer, index int, finding diagnose.Finding) error {
	if _, err := fmt.Fprintf(
		out,
		"Finding %d: %s\nSeverity: %s\nEvidence: %s\nExplanation: %s\n",
		index,
		finding.Title,
		finding.Severity,
		finding.Evidence,
		finding.Explanation,
	); err != nil {
		return err
	}

	if finding.Fix != "" {
		if _, err := fmt.Fprintf(out, "Recommendation: %s\n", finding.Fix); err != nil {
			return err
		}
	}

	return nil
}
