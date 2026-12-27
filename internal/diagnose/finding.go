package diagnose

import "fmt"

// Severity represents the importance of a diagnostic finding.
type Severity string

const (
	// SeverityLow indicates the low-impact finding.
	SeverityLow Severity = "low"
	// SeverityMedium indicates the moderate finding.
	SeverityMedium Severity = "medium"
	// SeverityHigh indicates the significant finding.
	SeverityHigh Severity = "high"
	// SeverityCritical indicates the critical finding.
	SeverityCritical Severity = "critical"
)

// String returns the textual representation of the severity.
func (s Severity) String() string {
	return string(s)
}

// Validate checks whether the severity is one of the supported values.
func (s Severity) Validate() error {
	switch s {
	case SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		return nil
	default:
		return fmt.Errorf("invalid severity: %q", s)
	}
}

// Finding is a structured, machine-readable diagnostic result.
type Finding struct {
	// Title is the short summary of the finding.
	Title string
	// Severity indicates the importance of the finding.
	Severity Severity
	// Evidence contains the measured evidence that triggered the finding.
	Evidence string
	// Explanation describes why the finding matters.
	Explanation string
	// Fix contains a suggested remediation.
	Fix string
}

// NewFinding creates a structured diagnostic finding without an explanation.
// It preserves compatibility with existing diagnostic rules.
func NewFinding(title string, severity Severity, evidence string, fix string) Finding {
	return Finding{
		Title:    title,
		Severity: severity,
		Evidence: evidence,
		Fix:      fix,
	}
}

// NewFindingWithExplanation creates a structured diagnostic finding with an explanation.
func NewFindingWithExplanation(title string, severity Severity, evidence string, explanation string, fix string) Finding {
	return Finding{
		Title:       title,
		Severity:    severity,
		Evidence:    evidence,
		Explanation: explanation,
		Fix:         fix,
	}
}
