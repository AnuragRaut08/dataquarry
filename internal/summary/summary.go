package summary

import (
	"fmt"
	"math"
)

// AddMeasurement accumulates nonnegative metadata without wrapping int64.
func AddMeasurement(total *int64, value int64, field string) error {
	if value < 0 {
		return fmt.Errorf("negative %s: %d", field, value)
	}
	if *total > math.MaxInt64-value {
		return fmt.Errorf("%s overflow", field)
	}
	*total += value
	return nil
}

// ColumnSummary contains derived measurements for a dataset column.
type ColumnSummary struct {
	Name              string
	Type              string
	LogicalType       string
	CompressedSize    int64
	UncompressedSize  int64
	NullCount         int64
	NullCountKnown    bool
	Repeated          bool // Leaf values can occur multiple times per dataset row.
	CompressionCodec  string
	CompressionCodecs []string
}

// Summary is a reusable, presentation-independent dataset summary.
type Summary struct {
	Format            string
	NumRows           int64
	NumColumns        int
	NumRowGroups      int
	CompressedSize    int64
	UncompressedSize  int64
	CompressionRatio  float64
	CompressionCodecs []string
	Columns           []ColumnSummary
}

// NewSummary creates a reusable dataset summary.
func NewSummary(
	format string,
	numRows int64,
	numRowGroups int,
	columns []ColumnSummary,
) (Summary, error) {
	if numRows < 0 || numRowGroups < 0 {
		return Summary{}, fmt.Errorf("negative row or row group count")
	}
	var compressed, uncompressed int64
	codecSet := make(map[string]struct{})
	codecs := make([]string, 0)

	for _, c := range columns {
		if err := AddMeasurement(&compressed, c.CompressedSize, "compressed size"); err != nil {
			return Summary{}, err
		}
		if err := AddMeasurement(&uncompressed, c.UncompressedSize, "uncompressed size"); err != nil {
			return Summary{}, err
		}

		columnCodecs := c.CompressionCodecs

		// Preserve compatibility with callers that only provide CompressionCodec.
		if len(columnCodecs) == 0 && c.CompressionCodec != "" {
			columnCodecs = []string{c.CompressionCodec}
		}

		for _, codec := range columnCodecs {
			if codec == "" {
				continue
			}

			if _, ok := codecSet[codec]; !ok {
				codecSet[codec] = struct{}{}
				codecs = append(codecs, codec)
			}
		}
	}

	ratio := 0.0
	if compressed > 0 {
		ratio = float64(uncompressed) / float64(compressed)
	}

	return Summary{
		Format:            format,
		NumRows:           numRows,
		NumColumns:        len(columns),
		NumRowGroups:      numRowGroups,
		CompressedSize:    compressed,
		UncompressedSize:  uncompressed,
		CompressionRatio:  ratio,
		CompressionCodecs: codecs,
		Columns:           columns,
	}, nil
}
