package parquet

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/parquet-go/parquet-go/encoding/thrift"
)

// Mirror only the Parquet footer fields leading to Statistics.null_count.
// parquet-go's format.Statistics loses the distinction between absent and zero.
type nullGroup struct {
	Columns []nullColumn `thrift:"1,required"`
}

type nullColumn struct {
	Metadata struct {
		Statistics struct {
			Count thrift.Null[int64] `thrift:"3,optional"`
		} `thrift:"12,optional"`
	} `thrift:"3,optional"`
}

func readNullCounts(file io.ReaderAt, size int64) ([]nullGroup, error) {
	var trailer [4]byte
	if _, err := file.ReadAt(trailer[:], size-8); err != nil {
		return nil, err
	}
	length := int64(binary.LittleEndian.Uint32(trailer[:]))
	if length == 0 || length > size-12 {
		return nil, fmt.Errorf("invalid footer length %d", length)
	}
	// Stream the projection so we don't keep another copy of the footer.
	section := io.NewSectionReader(file, size-8-length, length)
	reader := new(thrift.CompactProtocol).NewReader(bufio.NewReader(section))
	var footer struct {
		Groups []nullGroup `thrift:"4,required"`
	}
	if err := thrift.NewDecoder(reader).Decode(&footer); err != nil {
		return nil, err
	}
	return footer.Groups, nil
}
