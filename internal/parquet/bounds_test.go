package parquet

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	parquetgo "github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/format"
)

func TestMetadataBounds(t *testing.T) {
	type row struct{ ID int64 }
	path := filepath.Join(t.TempDir(), "bounds.parquet")
	if err := parquetgo.WriteFile(path, []row{{1}, {2}}, parquetgo.MaxRowsPerRowGroup(1)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		change     func(*format.FileMetaData)
	}{
		{"limit", "", func(f *format.FileMetaData) {
			f.RowGroups[0].Columns[0].MetaData.TotalCompressedSize = math.MaxInt64 - 1
			f.RowGroups[1].Columns[0].MetaData.TotalCompressedSize = 1
		}},
		{"compressed", "overflow", func(f *format.FileMetaData) { f.RowGroups[0].Columns[0].MetaData.TotalCompressedSize = math.MaxInt64 }},
		{"uncompressed", "overflow", func(f *format.FileMetaData) { f.RowGroups[0].Columns[0].MetaData.TotalUncompressedSize = math.MaxInt64 }},
		{"negative size", "negative", func(f *format.FileMetaData) { f.RowGroups[0].Columns[0].MetaData.TotalCompressedSize = -1 }},
		{"nulls", "overflow", func(f *format.FileMetaData) {
			f.RowGroups[0].Columns[0].MetaData.Statistics.NullCount = math.MaxInt64
			f.RowGroups[1].Columns[0].MetaData.Statistics.NullCount = 1
		}},
		{"rows", "overflow", func(f *format.FileMetaData) { f.RowGroups[0].NumRows = math.MaxInt64 }},
		{"negative rows", "negative", func(f *format.FileMetaData) { f.RowGroups[0].NumRows = -1 }},
		{"mismatch", "row count", func(f *format.FileMetaData) { f.NumRows++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, rewriteParquetFooter(t, data, tc.change), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadMetadata(path)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || got != nil {
					t.Fatalf("want %q error and no metadata, got %v, %v", tc.want, got, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.CompressedSize != math.MaxInt64 || got.CompressionRatio <= 0 {
				t.Fatalf("unexpected boundary result: %+v", got)
			}
		})
	}
}
