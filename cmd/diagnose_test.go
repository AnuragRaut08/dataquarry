package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/AnuragRaut08/dataquarry/internal/diagnose"
	parquetgo "github.com/parquet-go/parquet-go"
)

type diagnoseTestRecord struct {
	ID    int64   `parquet:"id"`
	Email *string `parquet:"email,optional"`
}

func createDiagnoseFixture(t *testing.T, records []diagnoseTestRecord) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "diagnose.parquet")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[diagnoseTestRecord](file)

	_, writeErr := writer.Write(records)
	closeWriterErr := writer.Close()
	closeFileErr := file.Close()

	if writeErr != nil {
		t.Fatal(writeErr)
	}
	if closeWriterErr != nil {
		t.Fatal(closeWriterErr)
	}
	if closeFileErr != nil {
		t.Fatal(closeFileErr)
	}

	return path
}

func runDiagnoseForTest(t *testing.T, path string) (string, error) {
	t.Helper()

	var output bytes.Buffer
	command := diagnoseCmd
	command.SetOut(&output)

	t.Cleanup(func() {
		command.SetOut(nil)
	})

	err := runDiagnose(command, []string{path})
	return output.String(), err
}

func TestRunDiagnoseReportsFindings(t *testing.T) {
	email := "user@example.com"

	path := createDiagnoseFixture(t, []diagnoseTestRecord{
		{ID: 1, Email: &email},
		{ID: 2, Email: nil},
		{ID: 3, Email: nil},
	})

	output, err := runDiagnoseForTest(t, path)
	if err != nil {
		t.Fatalf("runDiagnose returned an error: %v", err)
	}

	for _, expected := range []string{
		"Diagnostic Results",
		`Column "email" has a high null ratio`,
		"2 nulls out of 3 rows (66.7%)",
		"Severity: medium",
		"Row groups are much smaller than recommended",
		"Some Parquet row groups contain too few rows",
		"1 of 1 row groups contain fewer than 10000 rows",
		"row group 1 (3 rows)",
		"Severity: high",
		"Finding 1: Column \"email\" has a high null ratio\n" +
			"Severity: medium\n" +
			"Evidence: Column \"email\" has 2 nulls out of 3 rows (66.7%).\n" +
			"Explanation: A high proportion of missing values can make this column less useful for analysis and may indicate incomplete data collection.\n" +
			"Recommendation: Check whether the column is necessary and investigate why values are missing.\n",
		"Explanation: Small row groups can increase metadata overhead and reduce read efficiency for analytical workloads.\n" +
			"Recommendation: Rewrite the file using a larger target row group size, for example approximately 128 MiB.\n",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("output does not contain %q:\n%s", expected, output)
		}
	}
}

func TestWriteFindingWithoutRecommendation(t *testing.T) {
	finding := diagnose.Finding{
		Title:       "Test finding",
		Severity:    diagnose.Severity("medium"),
		Evidence:    "Test evidence",
		Explanation: "This explains why the finding matters.",
	}

	var output bytes.Buffer
	if err := writeFinding(&output, 1, finding); err != nil {
		t.Fatalf("writeFinding returned an error: %v", err)
	}

	got := output.String()
	if !strings.Contains(got, "Explanation: This explains why the finding matters.") {
		t.Errorf("expected explanation in output, got: %s", got)
	}
	if strings.Contains(got, "Recommendation:") {
		t.Errorf("did not expect a recommendation, got: %s", got)
	}
}

func TestRunDiagnoseMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.parquet")

	_, err := runDiagnoseForTest(t, path)
	if err == nil {
		t.Fatal("expected an error for a missing file")
	}

	if !strings.Contains(err.Error(), "open parquet file") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDiagnoseRequiresExactlyOneArgument(t *testing.T) {
	if err := diagnoseCmd.Args(diagnoseCmd, nil); err == nil {
		t.Fatal("expected an error when no file is provided")
	}

	if err := diagnoseCmd.Args(
		diagnoseCmd,
		[]string{"one.parquet", "two.parquet"},
	); err == nil {
		t.Fatal("expected an error when multiple files are provided")
	}
}

func TestRunDiagnoseDoesNotPrintResultsOnInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid.parquet")
	if err := os.WriteFile(path, []byte("not a valid parquet file"), 0o600); err != nil {
		t.Fatal(err)
	}

	output, err := runDiagnoseForTest(t, path)
	if err == nil {
		t.Fatal("expected an error for an invalid Parquet file")
	}
	if output != "" {
		t.Fatalf("expected no partial output after failure, got: %s", output)
	}
	if !strings.Contains(err.Error(), strconv.Quote(path)) {
		t.Fatalf("expected error to contain input path, got: %v", err)
	}
}

func TestRunDiagnoseDirectoryInput(t *testing.T) {
	path := t.TempDir()

	_, err := runDiagnoseForTest(t, path)
	if err == nil {
		t.Fatal("expected an error when input is a directory")
	}

	if !strings.Contains(err.Error(), "diagnose") {
		t.Fatalf("expected diagnose context in error, got: %v", err)
	}

	if !strings.Contains(err.Error(), strconv.Quote(path)) {
		t.Fatalf("expected error to contain directory path %q, got: %v", path, err)
	}
}

func TestCLICommandsReturnNonZeroExitStatusForInvalidInputs(t *testing.T) {
	binaryPath := filepath.Join(t.TempDir(), "dataquarry")

	if runtime.GOOS == "windows" {
		binaryPath += ".exe"
	}
	build := exec.Command("go", "build", "-o", binaryPath, "..")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("failed to build CLI: %v\n%s", err, output)
	}

	for _, commandName := range []string{"inspect", "diagnose"} {
		t.Run(commandName, func(t *testing.T) {
			t.Run("directory", func(t *testing.T) {
				directoryPath := t.TempDir()
				assertCLICommandFails(t, binaryPath, commandName, directoryPath)
			})

			t.Run("missing file", func(t *testing.T) {
				missingPath := filepath.Join(t.TempDir(), "missing.parquet")
				assertCLICommandFails(t, binaryPath, commandName, missingPath)
			})

			t.Run("corrupted file", func(t *testing.T) {
				corruptedPath := filepath.Join(t.TempDir(), "corrupted.parquet")
				if err := os.WriteFile(corruptedPath, []byte("not a valid parquet file"), 0600); err != nil {
					t.Fatalf("failed to create corrupted file: %v", err)
				}
				assertCLICommandFails(t, binaryPath, commandName, corruptedPath)
			})
		})
	}
}

func assertCLICommandFails(t *testing.T, binaryPath, commandName, inputPath string) {
	t.Helper()

	command := exec.Command(binaryPath, commandName, inputPath)
	output, err := command.CombinedOutput()

	if err == nil {
		t.Fatalf(
			"expected %s to exit with a non-zero status for %q; output: %s",
			commandName,
			inputPath,
			output,
		)
	}

	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected process exit error, got: %v", err)
	}

	if exitErr.ExitCode() == 0 {
		t.Fatal("expected non-zero exit status, got 0")
	}

	if !strings.Contains(string(output), strconv.Quote(inputPath)) {
		t.Errorf("expected output to contain input path %q, got: %s", inputPath, output)
	}
}
