package diagnose

import (
	"fmt"
	"strings"
)

const (
	// SmallRowGroupRowThreshold is the minimum recommended row count
	// used by this heuristic for an individual row group.
	SmallRowGroupRowThreshold int64 = 10_000
)

// SmallRowGroupRowFindings reports row groups containing fewer than
// SmallRowGroupRowThreshold rows.
//
// This is a row-count heuristic. Actual performance also depends on
// row width, workload, compression, and file characteristics.
func SmallRowGroupRowFindings(rowGroupRowCounts []int64) []Finding {
	if len(rowGroupRowCounts) == 0 {
		return nil
	}

	var affected []string

	for i, count := range rowGroupRowCounts {
		if count < SmallRowGroupRowThreshold {
			affected = append(
				affected,
				fmt.Sprintf("row group %d (%d rows)", i+1, count),
			)
		}
	}

	if len(affected) == 0 {
		return nil
	}

	return []Finding{
		NewFinding(
			"Some Parquet row groups contain too few rows",
			SeverityMedium,
			fmt.Sprintf(
				"%d of %d row groups contain fewer than %d rows: %s.",
				len(affected),
				len(rowGroupRowCounts),
				SmallRowGroupRowThreshold,
				strings.Join(affected, ", "),
			),
			"Consider rewriting the Parquet file with larger row groups. The 10,000-row threshold is a heuristic, not a universal optimum; consider row width and workload before changing row-group sizing.",
		),
	}
}
