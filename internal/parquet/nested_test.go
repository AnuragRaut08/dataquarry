package parquet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AnuragRaut08/dataquarry/internal/diagnose"
	parquetgo "github.com/parquet-go/parquet-go"
)

func TestNestedLeafMetadata(t *testing.T) {
	type user struct {
		ID *string `parquet:"id,gzip"`
	}
	type record struct {
		Flat   int64           `parquet:"user.id,snappy"`
		User   user            `parquet:"user"`
		Events []user          `parquet:"events,list"`
		Labels map[string]user `parquet:"labels"`
	}
	value := "alice"
	rows := []record{
		{Flat: 1, Events: []user{{ID: &value}}, Labels: map[string]user{"a": {ID: &value}}},
		{Flat: 2, User: user{ID: &value}, Events: []user{{}}, Labels: map[string]user{"b": {}}},
	}
	path := filepath.Join(t.TempDir(), "nested.parquet")
	if err := parquetgo.WriteFile(path, rows, parquetgo.MaxRowsPerRowGroup(1)); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMetadata(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{
		`user\.id`: 0, "user.id": 1, "events.list.element.id": 1,
		"labels.key_value.key": 0, "labels.key_value.value.id": 1,
	}
	if m.NumColumns != len(want) || m.NumRowGroups != 2 {
		t.Fatalf("unexpected shape: %v, %d groups", m.Schema, m.NumRowGroups)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	file, err := parquetgo.OpenFile(f, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	for i, col := range m.Columns {
		var compressed, uncompressed int64
		for _, group := range file.Metadata().RowGroups {
			chunk := group.Columns[i].MetaData
			compressed += chunk.TotalCompressedSize
			uncompressed += chunk.TotalUncompressedSize
		}
		if col.CompressedSize != compressed || col.UncompressedSize != uncompressed {
			t.Errorf("%s: got sizes %d/%d, want %d/%d", col.Name, col.CompressedSize, col.UncompressedSize, compressed, uncompressed)
		}
		nulls, ok := want[col.Name]
		if !ok || col.NullCount != nulls || col.CompressedSize <= 0 || col.UncompressedSize <= 0 || m.Schema[i] != col.Name {
			t.Errorf("wrong leaf metadata: %+v", col)
		}
		delete(want, col.Name)
		if col.Name == `user\.id` && (col.CompressionCodec != "SNAPPY" || col.Type != "INT64" || col.LogicalType != "INT(64,true)") {
			t.Errorf("wrong flat type/codec: %+v", col)
		}
		if col.Name == "user.id" && (col.CompressionCodec != "GZIP" || col.Type != "BYTE_ARRAY" || col.LogicalType != "STRING") {
			t.Errorf("wrong nested type/codec: %+v", col)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing leaves: %v", want)
	}
}

func TestFlatDottedNameIsPreserved(t *testing.T) {
	type row struct {
		ID int64 `parquet:"user.id"`
	}
	path := filepath.Join(t.TempDir(), "flat.parquet")
	if err := parquetgo.WriteFile(path, []row{{ID: 1}}); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMetadata(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Schema) != 1 || m.Schema[0] != "user.id" {
		t.Fatalf("unexpected schema: %v", m.Schema)
	}
}

func TestRepeatedLeavesDoNotProduceRowNullRatios(t *testing.T) {
	type item struct {
		ID *string `parquet:"id"`
	}
	type record struct {
		Profile item   `parquet:"profile"`
		Items   []item `parquet:"items,list"`
	}
	value := "ok"
	rows := []record{
		{Items: []item{{}, {ID: &value}, {ID: &value}}},
		{Profile: item{ID: &value}, Items: []item{{ID: &value}}},
	}
	path := filepath.Join(t.TempDir(), "lists.parquet")
	if err := parquetgo.WriteFile(path, rows); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMetadata(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Columns) != 2 {
		t.Fatalf("got %d columns, want 2: %+v", len(m.Columns), m.Columns)
	}

	if m.Columns[0].Name != "profile.id" || m.Columns[0].Repeated {
		t.Errorf("profile.id should be a non-repeated leaf: %+v", m.Columns[0])
	}
	if !m.Columns[0].NullCountKnown || m.Columns[0].NullCount != 1 {
		t.Errorf("unexpected profile.id null statistics: %+v", m.Columns[0])
	}

	if m.Columns[1].Name != "items.list.element.id" || !m.Columns[1].Repeated {
		t.Errorf("items.list.element.id should be a repeated leaf: %+v", m.Columns[1])
	}
	if !m.Columns[1].NullCountKnown || m.Columns[1].NullCount != 1 {
		t.Errorf("unexpected list null statistics: %+v", m.Columns[1])
	}
	if got := diagnose.HighNullRatioFindings(m.NumRows, m.Columns); len(got) != 1 || !strings.Contains(got[0].Title, "profile.id") {
		t.Fatalf("expected one row-level finding for profile.id, got %+v", got)
	}
}

func TestColumnNamesDeepEscaping(t *testing.T) {
	prefix := strings.Repeat("level.", 128)
	parts := strings.Split(prefix+"id", ".")
	got := columnNames([][]string{parts, {prefix + "id"}, {`a\.b`}})
	if got[0] != prefix+"id" || got[1] != strings.Repeat(`level\.`, 128)+"id" || got[2] != `a\\\.b` {
		t.Fatalf("unexpected escaped paths: %q", got)
	}
}
