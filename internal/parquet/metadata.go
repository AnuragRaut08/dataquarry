package parquet

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AnuragRaut08/dataquarry/internal/summary"
	parquetgo "github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/format"
)

// Metadata contains structural measurements extracted from a Parquet footer.
type Metadata struct {
	NumRows           int64
	NumColumns        int
	NumRowGroups      int
	RowGroupRowCounts []int64
	CompressedSize    int64
	UncompressedSize  int64
	CompressionRatio  float64
	Schema            []string
	CompressionCodecs []string
	Columns           []summary.ColumnSummary
	DetailedSchema    []SchemaField
}

// SchemaField represents one field in the Parquet schema hierarchy.
type SchemaField struct {
	Name         string
	PhysicalType string
	LogicalType  string
	Repetition   string
	Children     []SchemaField
}

// buildDetailedSchema preserves nested groups and extracts types from the
// schema nodes rather than inferring them from row values.
func buildDetailedSchema(fields []parquetgo.Field) []SchemaField {
	result := make([]SchemaField, 0, len(fields))

	for _, field := range fields {
		entry := SchemaField{
			Name:       field.Name(),
			Repetition: "REQUIRED",
		}

		if field.Optional() {
			entry.Repetition = "OPTIONAL"
		} else if field.Repeated() {
			entry.Repetition = "REPEATED"
		}

		typ := field.Type()

		// Logical annotations can exist on both primitive and group fields.
		if logical := typ.LogicalType(); logical != nil && logical.Value != nil {
			entry.LogicalType = logical.Value.String()
		}

		if field.Leaf() {
			// Physical types apply only to primitive fields.
			entry.PhysicalType = typ.Kind().String()
		} else {
			entry.Children = buildDetailedSchema(field.Fields())
		}

		result = append(result, entry)
	}

	return result
}

// compressionCodecName returns a stable display name for known codecs and
// preserves unknown codec values without relying on generated String methods.
func compressionCodecName(codec format.CompressionCodec) string {
	switch codec {
	case format.Uncompressed:
		return "UNCOMPRESSED"
	case format.Snappy:
		return "SNAPPY"
	case format.Gzip:
		return "GZIP"
	case format.LZO:
		return "LZO"
	case format.Brotli:
		return "BROTLI"
	case format.Lz4:
		return "LZ4"
	case format.Zstd:
		return "ZSTD"
	case format.Lz4Raw:
		return "LZ4_RAW"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", int32(codec))
	}
}

// Display ordinary paths as before. If two paths flatten to the same name,
// escape literal dots and backslashes throughout this schema to keep names unique.
func columnNames(paths [][]string) []string {
	names := make([]string, len(paths))
	seen := make(map[string]bool, len(paths))
	for i, path := range paths {
		name := strings.Join(path, ".")
		if seen[name] {
			escape := strings.NewReplacer("\\", "\\\\", ".", "\\.")
			for j, parts := range paths {
				escaped := make([]string, len(parts))
				for k, part := range parts {
					escaped[k] = escape.Replace(part)
				}
				names[j] = strings.Join(escaped, ".")
			}
			break
		}
		seen[name] = true
		names[i] = name
	}
	return names
}

// collectColumnChunkMetadata aggregates metadata from the column chunks
// present in each row group. Missing chunks are left uncounted.
type columnChunkResult struct {
	compressedSize         int64
	uncompressedSize       int64
	codecs                 map[string]struct{}
	columnCodecSets        []map[string]struct{}
	rowGroupsWithColumn    []int
	rowGroupsWithNullStats []int
}

func collectColumnChunkMetadata(
	rowGroups []format.RowGroup,
	columnIndexes map[string]int,
	columnSummaries []summary.ColumnSummary,
) columnChunkResult {
	result := columnChunkResult{
		codecs:                 make(map[string]struct{}),
		columnCodecSets:        make([]map[string]struct{}, len(columnSummaries)),
		rowGroupsWithColumn:    make([]int, len(columnSummaries)),
		rowGroupsWithNullStats: make([]int, len(columnSummaries)),
	}

	for _, rowGroup := range rowGroups {
		for _, column := range rowGroup.Columns {
			columnMetadata := column.MetaData
			name := strings.Join(columnMetadata.PathInSchema, ".")
			codec := columnMetadata.Codec.String()

			result.compressedSize += columnMetadata.TotalCompressedSize
			result.uncompressedSize += columnMetadata.TotalUncompressedSize

			if codec != "" {
				result.codecs[codec] = struct{}{}
			}

			index, ok := columnIndexes[name]
			if !ok {
				continue
			}

			if codec != "" {
				if result.columnCodecSets[index] == nil {
					result.columnCodecSets[index] = make(map[string]struct{})
				}
				result.columnCodecSets[index][codec] = struct{}{}
			}

			columnSummaries[index].CompressedSize += columnMetadata.TotalCompressedSize
			columnSummaries[index].UncompressedSize += columnMetadata.TotalUncompressedSize
			columnSummaries[index].Type = columnMetadata.Type.String()
			columnSummaries[index].CompressionCodec = codec
			result.rowGroupsWithColumn[index]++

			if columnMetadata.Statistics.NullCount > 0 {
				columnSummaries[index].NullCount += columnMetadata.Statistics.NullCount
				result.rowGroupsWithNullStats[index]++
			}
		}
	}

	return result
}

// ReadMetadata reads structural metadata from a Parquet file footer.
func ReadMetadata(path string) (*Metadata, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open parquet file %q: %w", path, err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat parquet file %q: %w", path, err)
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".csv", ".tsv", ".json", ".jsonl", ".ndjson", ".avro", ".orc":
		return nil, fmt.Errorf(
			"unsupported input format %q for %q: only Parquet files are supported",
			ext,
			path,
		)
	}

	if info.Size() < 8 {
		return nil, fmt.Errorf("invalid parquet file %q: file is too small", path)
	}

	pf, err := parquetgo.OpenFile(file, info.Size(), parquetgo.SkipPageIndex(true))
	if err != nil {
		return nil, fmt.Errorf("read parquet metadata from %q: %w", path, err)
	}

	footer := pf.Metadata()
	parquetSchema := pf.Schema()
	schemaColumns := parquetSchema.Columns()
	schema := columnNames(schemaColumns)
	columnSummaries := make([]summary.ColumnSummary, len(schemaColumns))
	rowGroupsWithColumn := make([]int, len(schemaColumns))
	columnCodecSets := make([]map[string]struct{}, len(schemaColumns))
	rowGroupsWithNullStats := make([]int, len(schemaColumns))

	for i, parts := range schemaColumns {
		leaf, ok := parquetSchema.Lookup(parts...)
		if !ok || leaf.ColumnIndex != i {
			return nil, fmt.Errorf("invalid parquet schema path %q", parts)
		}
		typ := leaf.Node.Type()
		columnSummaries[i].Name = schema[i]
		columnSummaries[i].Repeated = leaf.MaxRepetitionLevel > 0
		columnSummaries[i].Type = typ.Kind().String()
		if logical := typ.LogicalType(); logical != nil && logical.Value != nil {
			columnSummaries[i].LogicalType = logical.Value.String()
		}
	}

	codecSet := make(map[string]struct{})
	var compressedSize, uncompressedSize int64
	rowGroupRowCounts := make([]int64, 0, len(footer.RowGroups))

	for _, rowGroup := range footer.RowGroups {
		rowGroupRowCounts = append(rowGroupRowCounts, rowGroup.NumRows)
		for _, column := range rowGroup.Columns {
			columnMetadata := column.MetaData
			leaf, ok := parquetSchema.Lookup(columnMetadata.PathInSchema...)
			if !ok {
				return nil, fmt.Errorf("unknown parquet column path %q", columnMetadata.PathInSchema)
			}
			index := leaf.ColumnIndex
			codec := compressionCodecName(columnMetadata.Codec)

			compressedSize += columnMetadata.TotalCompressedSize
			uncompressedSize += columnMetadata.TotalUncompressedSize

			if codec != "" {
				codecSet[codec] = struct{}{}
			}

			if codec != "" {
				if columnCodecSets[index] == nil {
					columnCodecSets[index] = make(map[string]struct{})
				}
				columnCodecSets[index][codec] = struct{}{}
			}

			columnSummaries[index].CompressedSize += columnMetadata.TotalCompressedSize
			columnSummaries[index].UncompressedSize += columnMetadata.TotalUncompressedSize
			columnSummaries[index].Type = columnMetadata.Type.String()
			columnSummaries[index].CompressionCodec = codec

			rowGroupsWithColumn[index]++

			if columnMetadata.Statistics.NullCount > 0 {
				columnSummaries[index].NullCount += columnMetadata.Statistics.NullCount
				rowGroupsWithNullStats[index]++
			}
		}
	}

	for i := range columnSummaries {
		columnSummaries[i].NullCountKnown =
			rowGroupsWithColumn[i] > 0 &&
				rowGroupsWithColumn[i] == rowGroupsWithNullStats[i]

		columnCodecs := make([]string, 0, len(columnCodecSets[i]))
		for codec := range columnCodecSets[i] {
			columnCodecs = append(columnCodecs, codec)
		}
		sort.Strings(columnCodecs)

		columnSummaries[i].CompressionCodecs = columnCodecs
	}

	codecs := make([]string, 0, len(codecSet))
	for codec := range codecSet {
		codecs = append(codecs, codec)
	}
	sort.Strings(codecs)

	// Keep the shared summary model as the source of derived measurements.
	datasetSummary := summary.NewSummary(
		"parquet",
		footer.NumRows,
		len(footer.RowGroups),
		columnSummaries,
	)

	// Footer column-chunk totals also cover files with multiple row groups.
	// Use these totals directly so each chunk is counted exactly once.
	ratio := 0.0
	if compressedSize > 0 {
		ratio = float64(uncompressedSize) / float64(compressedSize)
	}

	detailedSchema := buildDetailedSchema(parquetSchema.Fields())

	return &Metadata{
		NumRows:           datasetSummary.NumRows,
		NumColumns:        len(schemaColumns),
		NumRowGroups:      datasetSummary.NumRowGroups,
		RowGroupRowCounts: rowGroupRowCounts,
		CompressedSize:    compressedSize,
		UncompressedSize:  uncompressedSize,
		CompressionRatio:  ratio,
		Schema:            schema,
		CompressionCodecs: codecs,
		Columns:           columnSummaries,
		DetailedSchema:    detailedSchema,
	}, nil
}
