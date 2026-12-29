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

type columnChunkResult struct {
	columnCodecSets                             []map[string]struct{}
	rowGroupsWithColumn, rowGroupsWithNullStats []int
	rowCounts                                   []int64
	rows                                        int64
}

// Collect by leaf index so nested and literal dotted paths remain distinct.
func collectColumnChunkMetadata(groups []format.RowGroup, schema *parquetgo.Schema, columns []summary.ColumnSummary, pageIndexes []format.ColumnIndex) (columnChunkResult, error) {
	result := columnChunkResult{
		columnCodecSets:        make([]map[string]struct{}, len(columns)),
		rowGroupsWithColumn:    make([]int, len(columns)),
		rowGroupsWithNullStats: make([]int, len(columns)),
		rowCounts:              make([]int64, 0, len(groups)),
	}
	pageIndexOffset := 0
	for i, group := range groups {
		if err := summary.AddMeasurement(&result.rows, group.NumRows, "row count"); err != nil {
			return columnChunkResult{}, fmt.Errorf("row group %d: %w", i, err)
		}
		result.rowCounts = append(result.rowCounts, group.NumRows)
		for columnChunkIndex, chunk := range group.Columns {
			m := chunk.MetaData
			leaf, ok := schema.Lookup(m.PathInSchema...)
			if !ok {
				return columnChunkResult{}, fmt.Errorf("unknown parquet column path %q", m.PathInSchema)
			}
			index := leaf.ColumnIndex
			col := &columns[index]
			if err := addChunk(col, m); err != nil {
				return columnChunkResult{}, fmt.Errorf("row group %d column %q: %w", i, col.Name, err)
			}
			if result.columnCodecSets[index] == nil {
				result.columnCodecSets[index] = make(map[string]struct{})
			}
			result.columnCodecSets[index][col.CompressionCodec] = struct{}{}
			result.rowGroupsWithColumn[index]++

			var chunkNullCount int64
			chunkNullCountKnown := false

			// Positive footer statistics are authoritative and must use the
			// overflow-safe aggregation path.
			if m.Statistics.NullCount > 0 {
				chunkNullCount = m.Statistics.NullCount
				chunkNullCountKnown = true
			} else {
				// Page indexes can explicitly establish a zero null count.
				pageIndexPosition := pageIndexOffset + columnChunkIndex
				if pageIndexPosition < len(pageIndexes) {
					pageIndex := pageIndexes[pageIndexPosition]
					if len(pageIndex.NullPages) > 0 &&
						len(pageIndex.NullCounts) == len(pageIndex.NullPages) {
						chunkNullCountKnown = true
						for _, count := range pageIndex.NullCounts {
							if count < 0 {
								chunkNullCountKnown = false
								break
							}
							if err := summary.AddMeasurement(&chunkNullCount, count, "null count"); err != nil {
								return columnChunkResult{}, fmt.Errorf("row group %d column %q: %w", i, col.Name, err)
							}
						}
					}
				}
			}

			if chunkNullCountKnown {
				if err := summary.AddMeasurement(&col.NullCount, chunkNullCount, "null count"); err != nil {
					return columnChunkResult{}, fmt.Errorf("row group %d column %q: %w", i, col.Name, err)
				}
				result.rowGroupsWithNullStats[index]++
			}
		}
		pageIndexOffset += len(group.Columns)
	}
	return result, nil
}

func addChunk(col *summary.ColumnSummary, m format.ColumnMetaData) error {
	if err := summary.AddMeasurement(&col.CompressedSize, m.TotalCompressedSize, "compressed size"); err != nil {
		return err
	}
	if err := summary.AddMeasurement(&col.UncompressedSize, m.TotalUncompressedSize, "uncompressed size"); err != nil {
		return err
	}
	col.Type = m.Type.String()
	col.CompressionCodec = compressionCodecName(m.Codec)
	return nil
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

	// Read page indexes separately to detect explicit zero null counts.
	var pageIndexes []format.ColumnIndex
	if len(footer.RowGroups) > 0 && len(footer.RowGroups[0].Columns) > 0 {
		indexes, _, indexErr := pf.ReadPageIndex()
		if indexErr == nil {
			pageIndexes = indexes
		}
	}

	parquetSchema := pf.Schema()
	schemaColumns := parquetSchema.Columns()
	schema := columnNames(schemaColumns)
	columnSummaries := make([]summary.ColumnSummary, len(schemaColumns))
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

	chunks, err := collectColumnChunkMetadata(footer.RowGroups, parquetSchema, columnSummaries, pageIndexes)
	if err != nil {
		return nil, fmt.Errorf("invalid parquet metadata in %q: %w", path, err)
	}
	if chunks.rows != footer.NumRows {
		return nil, fmt.Errorf("invalid parquet row count: footer reports %d, row groups total %d", footer.NumRows, chunks.rows)
	}

	for i := range columnSummaries {
		columnSummaries[i].NullCountKnown =
			chunks.rowGroupsWithColumn[i] > 0 &&
				chunks.rowGroupsWithColumn[i] == chunks.rowGroupsWithNullStats[i]

		columnCodecs := make([]string, 0, len(chunks.columnCodecSets[i]))
		for codec := range chunks.columnCodecSets[i] {
			columnCodecs = append(columnCodecs, codec)
		}
		sort.Strings(columnCodecs)

		columnSummaries[i].CompressionCodecs = columnCodecs
	}

	// Keep the shared summary model as the source of derived measurements.
	datasetSummary, err := summary.NewSummary(
		"parquet",
		footer.NumRows,
		len(footer.RowGroups),
		columnSummaries,
	)
	if err != nil {
		return nil, fmt.Errorf("invalid parquet metadata in %q: %w", path, err)
	}
	sort.Strings(datasetSummary.CompressionCodecs)

	detailedSchema := buildDetailedSchema(parquetSchema.Fields())

	return &Metadata{
		NumRows:           datasetSummary.NumRows,
		NumColumns:        len(schemaColumns),
		NumRowGroups:      datasetSummary.NumRowGroups,
		RowGroupRowCounts: chunks.rowCounts,
		CompressedSize:    datasetSummary.CompressedSize,
		UncompressedSize:  datasetSummary.UncompressedSize,
		CompressionRatio:  datasetSummary.CompressionRatio,
		Schema:            schema,
		CompressionCodecs: datasetSummary.CompressionCodecs,
		Columns:           columnSummaries,
		DetailedSchema:    detailedSchema,
	}, nil
}
