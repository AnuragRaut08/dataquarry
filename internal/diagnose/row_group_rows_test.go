package diagnose

import (
	"strings"
	"testing"
)

func TestSmallRowGroupRowFindings(t *testing.T) {
	tests := []struct {
		name         string
		rowCounts    []int64
		wantFindings int
		wantEvidence []string
	}{
		{
			name:         "all row groups are small",
			rowCounts:    []int64{100, 500, 9999},
			wantFindings: 1,
			wantEvidence: []string{"3 of 3", "row group 1 (100 rows)", "row group 2 (500 rows)", "row group 3 (9999 rows)"},
		},
		{
			name:         "all row groups are healthy",
			rowCounts:    []int64{10000, 20000, 50000},
			wantFindings: 0,
		},
		{
			name:         "mixed row group sizes",
			rowCounts:    []int64{5000, 15000, 2000},
			wantFindings: 1,
			wantEvidence: []string{"2 of 3", "row group 1 (5000 rows)", "row group 3 (2000 rows)"},
		},
		{
			name:         "exact threshold",
			rowCounts:    []int64{10000},
			wantFindings: 0,
		},
		{
			name:         "single small row group",
			rowCounts:    []int64{9999},
			wantFindings: 1,
			wantEvidence: []string{"1 of 1", "row group 1 (9999 rows)"},
		},
		{
			name:         "empty metadata",
			rowCounts:    []int64{},
			wantFindings: 0,
		},
		{
			name:         "missing metadata",
			rowCounts:    nil,
			wantFindings: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := SmallRowGroupRowFindings(tt.rowCounts)

			if len(findings) != tt.wantFindings {
				t.Fatalf(
					"got %d findings, want %d",
					len(findings),
					tt.wantFindings,
				)
			}

			if tt.wantFindings == 0 {
				return
			}

			finding := findings[0]

			if finding.Severity != SeverityMedium {
				t.Errorf("severity = %v, want %v", finding.Severity, SeverityMedium)
			}

			if finding.Title == "" {
				t.Error("finding title should not be empty")
			}

			if finding.Fix == "" {
				t.Error("finding recommendation should not be empty")
			}

			for _, expected := range tt.wantEvidence {
				if !strings.Contains(finding.Evidence, expected) {
					t.Errorf(
						"evidence %q does not contain %q",
						finding.Evidence,
						expected,
					)
				}
			}
		})
	}
}
