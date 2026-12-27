package diagnose

import "testing"

func TestNewFinding(t *testing.T) {
	f := NewFindingWithExplanation(
		"Row groups are much smaller than recommended",
		SeverityHigh,
		"Average row group size is 96.1 KiB across 40 row groups.",
		"Small row groups can increase metadata overhead and reduce read efficiency for analytical workloads.",
		"Rewrite the file using a larger target row group size.",
	)

	if f.Title != "Row groups are much smaller than recommended" {
		t.Fatal("unexpected title")
	}

	if f.Severity != SeverityHigh {
		t.Fatal("unexpected severity")
	}

	if f.Evidence == "" {
		t.Fatal("evidence should not be empty")
	}

	if f.Explanation == "" {
		t.Fatal("explanation should not be empty")
	}

	if f.Fix == "" {
		t.Fatal("fix should not be empty")
	}
}

func TestNewFindingWithoutExplanation(t *testing.T) {
	f := NewFinding(
		"Inconsistent column compression",
		SeverityMedium,
		"Column \"department\" uses multiple compression codecs: GZIP, SNAPPY.",
		"Configure the column to use a consistent compression codec.",
	)

	if f.Title != "Inconsistent column compression" {
		t.Fatal("unexpected title")
	}
	if f.Severity != SeverityMedium {
		t.Fatal("unexpected severity")
	}
	if f.Evidence == "" {
		t.Fatal("evidence should not be empty")
	}
	if f.Explanation != "" {
		t.Fatal("explanation should be empty")
	}
	if f.Fix == "" {
		t.Fatal("fix should not be empty")
	}
}

func TestSeverityValues(t *testing.T) {
	values := []Severity{
		SeverityLow,
		SeverityMedium,
		SeverityHigh,
		SeverityCritical,
	}

	if len(values) != 4 {
		t.Fatal("unexpected severity count")
	}
}

func TestSeverityString(t *testing.T) {
	tests := []struct {
		severity Severity
		want     string
	}{
		{SeverityLow, "low"},
		{SeverityMedium, "medium"},
		{SeverityHigh, "high"},
		{SeverityCritical, "critical"},
	}

	for _, tt := range tests {
		if got := tt.severity.String(); got != tt.want {
			t.Errorf("%q.String() = %q, want %q", tt.severity, got, tt.want)
		}
	}
}

func TestSeverityValidate(t *testing.T) {
	tests := []struct {
		severity Severity
		wantErr  bool
	}{
		{SeverityLow, false},
		{SeverityMedium, false},
		{SeverityHigh, false},
		{SeverityCritical, false},
		{Severity("unknown"), true},
	}

	for _, tt := range tests {
		err := tt.severity.Validate()
		if (err != nil) != tt.wantErr {
			t.Errorf("%q.Validate() error = %v, wantErr %v", tt.severity, err, tt.wantErr)
		}
	}
}
