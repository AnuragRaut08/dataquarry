package parquet

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/AnuragRaut08/dataquarry/internal/summary"
	parquetgo "github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/encoding/thrift"
	"github.com/parquet-go/parquet-go/format"
)

func TestReadMetadataMissingFile(t *testing.T) {
	_, err := ReadMetadata(filepath.Join(t.TempDir(), "missing.parquet"))
	if err == nil {
		t.Fatal("expected error for missing file")
	}

	if !strings.Contains(err.Error(), "open parquet file") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestReadMetadataTooSmallFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "invalid.parquet")

	if err := os.WriteFile(path, []byte("PAR1"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := ReadMetadata(path)
	if err == nil {
		t.Fatal("expected error for invalid parquet file")
	}

	if !strings.Contains(err.Error(), "file is too small") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestReadMetadataCorruptedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "corrupted.parquet")

	data := make([]byte, 8)
	copy(data[:4], []byte("PAR1"))
	copy(data[4:], []byte("PAR1"))

	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := ReadMetadata(path)
	if err == nil {
		t.Fatal("expected error for corrupted parquet file")
	}
}

type testRecord struct {
	ID   int64  `parquet:"id"`
	Name string `parquet:"name"`
}

func TestReadMetadataValidParquet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "valid.parquet")

	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[testRecord](file)

	_, err = writer.Write([]testRecord{
		{ID: 1, Name: "alice"},
		{ID: 2, Name: "bob"},
	})
	if err != nil {
		file.Close()
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		file.Close()
		t.Fatal(err)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}

	if metadata.NumRows != 2 {
		t.Fatalf("expected 2 rows, got %d", metadata.NumRows)
	}

	if metadata.NumColumns != 2 {
		t.Fatalf("expected 2 columns, got %d", metadata.NumColumns)
	}

	if metadata.CompressedSize <= 0 {
		t.Fatalf("expected positive compressed size, got %d", metadata.CompressedSize)
	}

	if metadata.UncompressedSize <= 0 {
		t.Fatalf("expected positive uncompressed size, got %d", metadata.UncompressedSize)
	}

	if metadata.CompressionRatio <= 0 {
		t.Fatalf("expected positive compression ratio, got %f", metadata.CompressionRatio)
	}

	expectedRatio := float64(metadata.UncompressedSize) / float64(metadata.CompressedSize)
	if metadata.CompressionRatio != expectedRatio {
		t.Fatalf("expected compression ratio %f, got %f", expectedRatio, metadata.CompressionRatio)
	}

	if metadata.NumRowGroups < 1 {
		t.Fatalf("expected at least 1 row group, got %d", metadata.NumRowGroups)
	}

	if len(metadata.Schema) != 2 {
		t.Fatalf("expected 2 schema fields, got %d: %v", len(metadata.Schema), metadata.Schema)
	}

	if len(metadata.CompressionCodecs) == 0 {
		t.Fatal("expected at least one compression codec")
	}
}

type nullableTestRecord struct {
	ID    int64   `parquet:"id"`
	Email *string `parquet:"email"`
}

func TestReadMetadataNullCountStatistics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "null-counts.parquet")

	email := "alice@example.com"
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[nullableTestRecord](file)
	_, err = writer.Write([]nullableTestRecord{
		{ID: 1, Email: &email},
		{ID: 2, Email: nil},
		{ID: 3, Email: nil},
	})
	if err != nil {
		_ = writer.Close()
		_ = file.Close()
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}

	if len(metadata.DetailedSchema) != 2 {
		t.Fatalf("DetailedSchema has %d fields, want 2: %+v", len(metadata.DetailedSchema), metadata.DetailedSchema)
	}

	if metadata.DetailedSchema[0].Name != "id" ||
		metadata.DetailedSchema[0].Repetition != "REQUIRED" {
		t.Errorf("id schema field = %+v, want REQUIRED", metadata.DetailedSchema[0])
	}

	if metadata.DetailedSchema[1].Name != "email" ||
		metadata.DetailedSchema[1].Repetition != "OPTIONAL" {
		t.Errorf("email schema field = %+v, want OPTIONAL", metadata.DetailedSchema[1])
	}

	if metadata.DetailedSchema[0].PhysicalType == "" ||
		metadata.DetailedSchema[1].PhysicalType == "" {
		t.Error("expected physical types for both primitive fields")
	}

	if len(metadata.Columns) != 2 {
		t.Fatalf("got %d columns, want 2", len(metadata.Columns))
	}

	columns := make(map[string]summary.ColumnSummary)
	for _, column := range metadata.Columns {
		if _, exists := columns[column.Name]; exists {
			t.Fatalf("duplicate column summary: %q", column.Name)
		}
		columns[column.Name] = column
	}

	emailColumn, ok := columns["email"]
	if !ok {
		t.Fatal("email column not found")
	}
	if emailColumn.NullCount != 2 {
		t.Errorf("email null count = %d, want 2", emailColumn.NullCount)
	}
	if !emailColumn.NullCountKnown {
		t.Error("email null count should be known when positive statistics are present")
	}

	idColumn, ok := columns["id"]
	if !ok {
		t.Fatal("id column not found")
	}
	if !idColumn.NullCountKnown {
		t.Error("id zero null count should be known when page-index statistics are present")
	}
}

func TestReadMetadataZeroNullCount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zero-nulls.parquet")

	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[testRecord](file)
	_, err = writer.Write([]testRecord{
		{ID: 1, Name: "alice"},
		{ID: 2, Name: "bob"},
	})
	if err != nil {
		_ = writer.Close()
		_ = file.Close()
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}

	if len(metadata.Columns) == 0 {
		t.Fatal("expected columns in metadata")
	}
	for _, column := range metadata.Columns {
		if column.NullCount != 0 {
			t.Errorf("column %q: expected zero nulls, got %d", column.Name, column.NullCount)
		}
		if !column.NullCountKnown {
			t.Errorf("column %q: expected zero null count to be known", column.Name)
		}
	}
}

func TestReadMetadataEmptyParquetDataset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.parquet")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[testRecord](file)
	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed for empty dataset: %v", err)
	}
	if metadata.NumRows != 0 {
		t.Errorf("NumRows = %d, want 0", metadata.NumRows)
	}
	if metadata.NumRowGroups != 0 {
		t.Errorf("NumRowGroups = %d, want 0", metadata.NumRowGroups)
	}
	if len(metadata.CompressionCodecs) != 0 {
		t.Errorf("CompressionCodecs = %v, want empty", metadata.CompressionCodecs)
	}
	if len(metadata.RowGroupRowCounts) != 0 {
		t.Errorf("RowGroupRowCounts = %v, want empty", metadata.RowGroupRowCounts)
	}
	if metadata.CompressionRatio != 0 {
		t.Errorf("CompressionRatio = %f, want 0", metadata.CompressionRatio)
	}
	for _, column := range metadata.Columns {
		if column.NullCountKnown {
			t.Errorf("column %q in an empty dataset should not claim a known null count", column.Name)
		}
		if len(column.CompressionCodecs) != 0 {
			t.Errorf("column %q CompressionCodecs = %v, want empty",
				column.Name, column.CompressionCodecs)
		}
	}
}

func TestReadMetadataNullCountsAcrossRowGroups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "multi-row-group.parquet")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[nullableTestRecord](
		file,
		parquetgo.MaxRowsPerRowGroup(1),
	)
	email := "alice@example.com"
	_, err = writer.Write([]nullableTestRecord{
		{ID: 1, Email: &email},
		{ID: 2, Email: nil},
		{ID: 3, Email: nil},
	})
	if err != nil {
		_ = writer.Close()
		_ = file.Close()
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}
	if metadata.NumRowGroups != 3 {
		t.Fatalf("NumRowGroups = %d, want 3", metadata.NumRowGroups)
	}

	wantCodecs := []string{"UNCOMPRESSED"}
	if len(metadata.CompressionCodecs) != len(wantCodecs) {
		t.Fatalf("dataset CompressionCodecs = %v, want %v",
			metadata.CompressionCodecs, wantCodecs)
	}
	for i, codec := range wantCodecs {
		if metadata.CompressionCodecs[i] != codec {
			t.Errorf("dataset CompressionCodecs[%d] = %q, want %q",
				i, metadata.CompressionCodecs[i], codec)
		}
	}

	if len(metadata.RowGroupRowCounts) != 3 {
		t.Fatalf("RowGroupRowCounts length = %d, want 3", len(metadata.RowGroupRowCounts))
	}
	for i, count := range metadata.RowGroupRowCounts {
		if count != 1 {
			t.Errorf("RowGroupRowCounts[%d] = %d, want 1", i, count)
		}
	}

	columns := make(map[string]summary.ColumnSummary)
	for _, column := range metadata.Columns {
		columns[column.Name] = column
	}

	emailColumn, ok := columns["email"]
	if !ok {
		t.Fatal("email column not found")
	}
	if emailColumn.NullCount != 2 {
		t.Errorf("email NullCount = %d, want 2", emailColumn.NullCount)
	}

	if len(emailColumn.CompressionCodecs) != 1 ||
		emailColumn.CompressionCodecs[0] != "UNCOMPRESSED" {
		t.Errorf("email CompressionCodecs = %v, want [UNCOMPRESSED]",
			emailColumn.CompressionCodecs)
	}
	if !emailColumn.NullCountKnown {
		t.Error("email null count should be known when page-index statistics are present")
	}

	idColumn, ok := columns["id"]
	if !ok {
		t.Fatal("id column not found")
	}
	if !idColumn.NullCountKnown {
		t.Error("id null count should be known when page-index statistics are present")
	}

	if len(idColumn.CompressionCodecs) != 1 ||
		idColumn.CompressionCodecs[0] != "UNCOMPRESSED" {
		t.Errorf("id CompressionCodecs = %v, want [UNCOMPRESSED]",
			idColumn.CompressionCodecs)
	}
}

func TestReadMetadataInspectionFixture(t *testing.T) {
	path := filepath.Join("testdata", "inspection.parquet")

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}

	if metadata.NumRows != 6 {
		t.Errorf("NumRows = %d, want 6", metadata.NumRows)
	}
	if metadata.NumColumns != 4 {
		t.Errorf("NumColumns = %d, want 4", metadata.NumColumns)
	}
	if metadata.NumRowGroups != 3 {
		t.Errorf("NumRowGroups = %d, want 3", metadata.NumRowGroups)
	}

	expectedSchema := []string{"id", "name", "department", "salary"}
	if len(metadata.Schema) != len(expectedSchema) {
		t.Fatalf("Schema = %v, want %v", metadata.Schema, expectedSchema)
	}
	for i, expected := range expectedSchema {
		if metadata.Schema[i] != expected {
			t.Errorf("Schema[%d] = %q, want %q", i, metadata.Schema[i], expected)
		}
	}

	expectedCodecs := []string{"SNAPPY"}
	if len(metadata.CompressionCodecs) != len(expectedCodecs) {
		t.Fatalf("CompressionCodecs = %v, want %v",
			metadata.CompressionCodecs, expectedCodecs)
	}
	for i, expected := range expectedCodecs {
		if metadata.CompressionCodecs[i] != expected {
			t.Errorf("CompressionCodecs[%d] = %q, want %q",
				i, metadata.CompressionCodecs[i], expected)
		}
	}
}

func TestReadMetadataUnsupportedFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.csv")
	if err := os.WriteFile(path, []byte("id,name\n1,alice\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := ReadMetadata(path)
	if err == nil {
		t.Fatal("expected an unsupported format error")
	}

	if !strings.Contains(err.Error(), "unsupported input format") {
		t.Fatalf("expected unsupported format error, got: %v", err)
	}

	if !strings.Contains(err.Error(), strconv.Quote(path)) {
		t.Fatalf("expected error to include input path, got: %v", err)
	}
}

func TestReadMetadataPhysicalAndLogicalTypes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "types.parquet")

	type record struct {
		ID   int64  `parquet:"id"`
		Name string `parquet:"name"`
	}

	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[record](file)
	if _, err := writer.Write([]record{
		{ID: 1, Name: "Alice"},
	}); err != nil {
		_ = writer.Close()
		_ = file.Close()
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatal(err)
	}

	columns := make(map[string]summary.ColumnSummary)
	for _, column := range metadata.Columns {
		columns[column.Name] = column
	}

	if got := columns["id"].Type; got != "INT64" {
		t.Errorf("id physical type = %q, want INT64", got)
	}

	if got := columns["name"].Type; got != "BYTE_ARRAY" {
		t.Errorf("name physical type = %q, want BYTE_ARRAY", got)
	}

	if got := columns["name"].LogicalType; got != "STRING" {
		t.Errorf("name logical type = %q, want STRING", got)
	}

}

// rewriteParquetFooter changes footer metadata while preserving the original
// file data and page-index offsets. The resulting file is intended only for
// ReadMetadata tests, not for reading Parquet rows.
func rewriteParquetFooter(
	t *testing.T,
	data []byte,
	mutate func(*format.FileMetaData),
) []byte {
	t.Helper()

	if len(data) < 8 {
		t.Fatal("Parquet data is too small to contain a footer")
	}

	footerSize := int(binary.LittleEndian.Uint32(data[len(data)-8 : len(data)-4]))
	footerStart := len(data) - 8 - footerSize

	if footerSize <= 0 || footerStart < 4 {
		t.Fatalf("invalid Parquet footer size: %d", footerSize)
	}

	var metadata format.FileMetaData
	footer := data[footerStart : len(data)-8]

	if err := thrift.Unmarshal(new(thrift.CompactProtocol), footer, &metadata); err != nil {
		t.Fatalf("unmarshal Parquet footer: %v", err)
	}

	mutate(&metadata)

	newFooter, err := thrift.Marshal(new(thrift.CompactProtocol), &metadata)
	if err != nil {
		t.Fatalf("marshal Parquet footer: %v", err)
	}

	result := append([]byte(nil), data[:footerStart]...)
	result = append(result, newFooter...)

	var trailer [8]byte
	binary.LittleEndian.PutUint32(trailer[:4], uint32(len(newFooter)))
	copy(trailer[4:], "PAR1")

	return append(result, trailer[:]...)
}

func TestReadMetadataColumnMissingFromRowGroup(t *testing.T) {
	schema := parquetgo.SchemaOf(struct {
		ID     int64 `parquet:"id"`
		Salary int64 `parquet:"salary"`
	}{})
	columns := []summary.ColumnSummary{
		{Name: "id"},
		{Name: "salary"},
	}

	makeChunk := func(name string, compressed, uncompressed int64) format.ColumnChunk {
		return format.ColumnChunk{
			MetaData: format.ColumnMetaData{
				PathInSchema:          []string{name},
				Codec:                 format.Snappy,
				Type:                  format.Int64,
				TotalCompressedSize:   compressed,
				TotalUncompressedSize: uncompressed,
			},
		}
	}

	rowGroups := []format.RowGroup{
		{
			Columns: []format.ColumnChunk{
				makeChunk("id", 10, 20),
				makeChunk("salary", 30, 60),
			},
		},
		{
			Columns: []format.ColumnChunk{
				makeChunk("id", 15, 25),
			},
		},
		{
			Columns: []format.ColumnChunk{
				makeChunk("id", 12, 22),
				makeChunk("salary", 35, 70),
			},
		},
	}

	counts := make([]nullGroup, len(rowGroups))
	for i, group := range rowGroups {
		counts[i].Columns = make([]nullColumn, len(group.Columns))
	}
	got, err := collectColumnChunkMetadata(rowGroups, counts, schema, columns, nil)
	if err != nil {
		t.Fatal(err)
	}

	if got.rowGroupsWithColumn[1] != 2 {
		t.Errorf("salary chunks counted = %d, want 2",
			got.rowGroupsWithColumn[1])
	}

	if columns[1].CompressedSize != 65 {
		t.Errorf("salary CompressedSize = %d, want 65",
			columns[1].CompressedSize)
	}

	if columns[1].UncompressedSize != 130 {
		t.Errorf("salary UncompressedSize = %d, want 130",
			columns[1].UncompressedSize)
	}

	if len(got.columnCodecSets[1]) != 1 {
		t.Fatalf("salary codec set = %v, want one codec",
			got.columnCodecSets[1])
	}

	if _, ok := got.columnCodecSets[1]["SNAPPY"]; !ok {
		t.Errorf("salary codec set = %v, want SNAPPY",
			got.columnCodecSets[1])
	}

	if got.rowGroupsWithColumn[1] == 3 {
		t.Error("salary should not be counted as present in all three row groups")
	}
}

func TestReadMetadataDifferentCompressionAcrossRowGroups(t *testing.T) {
	original, err := os.ReadFile(filepath.Join("testdata", "inspection.parquet"))
	if err != nil {
		t.Fatalf("read inspection fixture: %v", err)
	}

	mixed := rewriteParquetFooter(t, original, func(metadata *format.FileMetaData) {
		if len(metadata.RowGroups) < 2 {
			t.Fatalf("fixture has %d row groups, want at least 2", len(metadata.RowGroups))
		}

		found := false
		for i := range metadata.RowGroups[1].Columns {
			column := &metadata.RowGroups[1].Columns[i]
			if strings.Join(column.MetaData.PathInSchema, ".") == "salary" {
				column.MetaData.Codec = format.Zstd
				found = true
				break
			}
		}

		if !found {
			t.Fatal("salary column not found in second row group")
		}
	})

	path := filepath.Join(t.TempDir(), "mixed-compression.parquet")
	if err := os.WriteFile(path, mixed, 0o644); err != nil {
		t.Fatalf("write mixed-codec fixture: %v", err)
	}

	got, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata() error: %v", err)
	}

	if got.NumRowGroups != 3 {
		t.Fatalf("NumRowGroups = %d, want 3", got.NumRowGroups)
	}

	var salary *summary.ColumnSummary
	for i := range got.Columns {
		if got.Columns[i].Name == "salary" {
			salary = &got.Columns[i]
			break
		}
	}

	if salary == nil {
		t.Fatal("salary column not found")
	}

	want := []string{"SNAPPY", "ZSTD"}
	if len(salary.CompressionCodecs) != len(want) {
		t.Fatalf("salary CompressionCodecs = %v, want %v", salary.CompressionCodecs, want)
	}

	for i, codec := range want {
		if salary.CompressionCodecs[i] != codec {
			t.Errorf("salary CompressionCodecs[%d] = %q, want %q",
				i, salary.CompressionCodecs[i], codec)
		}
	}
}

type nestedTestAddress struct {
	City string `parquet:"city"`
}

type nestedTestRecord struct {
	Billing  nestedTestAddress `parquet:"billing"`
	Shipping nestedTestAddress `parquet:"shipping"`
}

func TestReadMetadataDetailedNestedSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested-schema.parquet")

	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[nestedTestRecord](file)
	_, err = writer.Write([]nestedTestRecord{
		{
			Billing:  nestedTestAddress{City: "Pune"},
			Shipping: nestedTestAddress{City: "Mumbai"},
		},
	})
	if err != nil {
		_ = writer.Close()
		_ = file.Close()
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}

	if len(metadata.DetailedSchema) != 2 {
		t.Fatalf("got %d top-level fields, want 2: %+v",
			len(metadata.DetailedSchema), metadata.DetailedSchema)
	}

	for i, parentName := range []string{"billing", "shipping"} {
		parent := metadata.DetailedSchema[i]

		if parent.Name != parentName {
			t.Errorf("parent %d name = %q, want %q", i, parent.Name, parentName)
		}
		if len(parent.Children) != 1 {
			t.Fatalf("%s has %d children, want 1: %+v",
				parentName, len(parent.Children), parent.Children)
		}

		child := parent.Children[0]
		if child.Name != "city" {
			t.Errorf("%s child name = %q, want city", parentName, child.Name)
		}
		if child.PhysicalType != "BYTE_ARRAY" {
			t.Errorf("%s.city physical type = %q, want BYTE_ARRAY",
				parentName, child.PhysicalType)
		}
		if child.LogicalType != "STRING" {
			t.Errorf("%s.city logical type = %q, want STRING",
				parentName, child.LogicalType)
		}
	}
}

// TestBuildDetailedSchemaWithoutLogicalType verifies that primitive fields
// without a logical annotation retain an empty logical type.
func TestBuildDetailedSchemaWithoutLogicalType(t *testing.T) {
	fields := parquetgo.Group{
		"flag": parquetgo.Required(parquetgo.Leaf(parquetgo.BooleanType)),
	}.Fields()

	got := buildDetailedSchema(fields)

	if len(got) != 1 {
		t.Fatalf("got %d fields, want 1", len(got))
	}

	field := got[0]

	if field.Name != "flag" {
		t.Errorf("Name = %q, want %q", field.Name, "flag")
	}
	if field.PhysicalType != "BOOLEAN" {
		t.Errorf("PhysicalType = %q, want BOOLEAN", field.PhysicalType)
	}
	if field.LogicalType != "" {
		t.Errorf("LogicalType = %q, want empty string", field.LogicalType)
	}
	if field.Repetition != "REQUIRED" {
		t.Errorf("Repetition = %q, want REQUIRED", field.Repetition)
	}
}

// TestBuildDetailedSchemaPreservesMapLogicalType verifies that logical
// annotations on group fields are preserved without assigning a physical type.
func TestBuildDetailedSchemaPreservesMapLogicalType(t *testing.T) {
	fields := parquetgo.Group{
		"attributes": parquetgo.Required(
			parquetgo.Map(parquetgo.String(), parquetgo.String()),
		),
	}.Fields()

	got := buildDetailedSchema(fields)

	if len(got) != 1 {
		t.Fatalf("got %d fields, want 1", len(got))
	}

	field := got[0]

	if field.LogicalType != "MAP" {
		t.Errorf("LogicalType = %q, want MAP", field.LogicalType)
	}

	if field.PhysicalType != "" {
		t.Errorf("PhysicalType = %q, want empty for group field", field.PhysicalType)
	}

	if len(field.Children) == 0 {
		t.Error("expected nested children for MAP group")
	}
}

func TestReadMetadataMissingNullStatistics(t *testing.T) {
	type record struct{ Value *string }
	value := "only value"
	path := filepath.Join(t.TempDir(), "counts.parquet")
	if err := parquetgo.WriteFile(path, []record{{nil}, {&value}}, parquetgo.MaxRowsPerRowGroup(1)); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name                                     string
		omitStats, omitCount, keepIndexes, known bool
	}{
		{name: "explicit zero", known: true},
		{name: "missing null_count", omitCount: true},
		{name: "absent Statistics", omitStats: true},
		{name: "page index fallback", omitStats: true, keepIndexes: true, known: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var target format.ColumnMetaData
			data := rewriteParquetFooter(t, original, func(meta *format.FileMetaData) {
				target = meta.RowGroups[1].Columns[0].MetaData
				if !tc.keepIndexes {
					for _, group := range meta.RowGroups {
						c := &group.Columns[0]
						c.ColumnIndexOffset, c.ColumnIndexLength = 0, 0
						c.OffsetIndexOffset, c.OffsetIndexLength = 0, 0
					}
				}
			})
			if tc.omitStats || tc.omitCount {
				data = omitFooterNullCount(t, data, target, tc.omitStats)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadMetadata(path)
			if err != nil {
				t.Fatal(err)
			}
			// The first group contributes one null. Never expose a partial sum.
			var want int64
			if tc.known {
				want = 1
			}
			if c := got.Columns[0]; c.NullCountKnown != tc.known || c.NullCount != want {
				t.Fatalf("got count %d (known %t), want %d (known %t)", c.NullCount, c.NullCountKnown, want, tc.known)
			}
		})
	}
}

// format.ColumnMetaData always writes Statistics and its zero null_count.
// Encode the required fields directly so field 12 can be omitted entirely.
func omitFooterNullCount(t *testing.T, data []byte, m format.ColumnMetaData, omitStats bool) []byte {
	t.Helper()
	type stats struct {
		Distinct int64 `thrift:"4"`
	}
	replacement := struct {
		Type             format.Type                   `thrift:"1,required"`
		Encoding         thrift.Slice[format.Encoding] `thrift:"2,required"`
		Path             thrift.Slice[string]          `thrift:"3,required"`
		Codec            format.CompressionCodec       `thrift:"4,required"`
		Values           int64                         `thrift:"5,required"`
		Uncompressed     int64                         `thrift:"6,required"`
		Compressed       int64                         `thrift:"7,required"`
		DataOffset       int64                         `thrift:"9,required"`
		DictionaryOffset int64                         `thrift:"11,optional"`
		Statistics       *stats                        `thrift:"12,optional"`
	}{m.Type, m.Encoding, m.PathInSchema, m.Codec, m.NumValues, m.TotalUncompressedSize, m.TotalCompressedSize, m.DataPageOffset, m.DictionaryPageOffset, nil}
	if !omitStats {
		replacement.Statistics = &stats{Distinct: 1}
	}
	protocol := new(thrift.CompactProtocol)
	old, err := thrift.Marshal(protocol, &m)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := thrift.Marshal(protocol, &replacement)
	if err != nil {
		t.Fatal(err)
	}
	start := len(data) - 8 - int(binary.LittleEndian.Uint32(data[len(data)-8:]))
	footer := data[start : len(data)-8]
	if bytes.Count(footer, old) != 1 {
		t.Fatal("expected one matching column chunk")
	}
	footer = bytes.Replace(footer, old, updated, 1)
	data = append(data[:start], footer...)
	data = binary.LittleEndian.AppendUint32(data, uint32(len(footer)))
	return append(data, "PAR1"...)
}

func TestReadMetadataAllNullValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "all-null.parquet")

	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	writer := parquetgo.NewGenericWriter[nullableTestRecord](file)
	_, err = writer.Write([]nullableTestRecord{
		{ID: 1, Email: nil},
		{ID: 2, Email: nil},
		{ID: 3, Email: nil},
	})
	if err != nil {
		_ = writer.Close()
		_ = file.Close()
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	metadata, err := ReadMetadata(path)
	if err != nil {
		t.Fatalf("ReadMetadata failed: %v", err)
	}

	var emailColumn *summary.ColumnSummary
	for i := range metadata.Columns {
		if metadata.Columns[i].Name == "email" {
			emailColumn = &metadata.Columns[i]
			break
		}
	}

	if emailColumn == nil {
		t.Fatal("email column not found")
	}
	if emailColumn.NullCount != 3 {
		t.Errorf("email NullCount = %d, want 3", emailColumn.NullCount)
	}
	if !emailColumn.NullCountKnown {
		t.Error("email null count should be known")
	}
}
