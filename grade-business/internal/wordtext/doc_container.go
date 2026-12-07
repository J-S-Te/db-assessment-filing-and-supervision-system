package wordtext

import (
	"encoding/binary"
	"io"

	"github.com/richardlehane/mscfb"
)

type limitedDOCReader struct {
	io.ReaderAt
	reads int
}

// ReadAt 用途 为 DOC 容器格式检查限制文件分配表和目录读取次数。
// 参数 output、offset 为读取缓冲及原件偏移。
// 返回值 读取字节数或容器格式与读取错误。
func (r *limitedDOCReader) ReadAt(output []byte, offset int64) (int, error) {
	if r.reads >= 256 {
		return 0, ErrInvalid
	}
	r.reads++
	return r.ReaderAt.ReadAt(output, offset)
}

// ValidateDOCContainer 用途 在上传与转换前仅校验 Word 容器类型和加密标志。
// 参数 source、size 为原件内容流及真实大小。
// 返回值 结构合法时为空，否则为格式或大小错误。
func ValidateDOCContainer(source io.ReaderAt, size int64) error {
	if size < 512 || size > maxDOCXConversionBytes {
		return ErrInvalid
	}
	archive, err := mscfb.New(&limitedDOCReader{ReaderAt: io.NewSectionReader(source, 0, size)})
	if err != nil {
		return ErrInvalid
	}
	var document *mscfb.File
	tables := make(map[string]int, 2)
	for _, entry := range archive.File {
		if len(entry.Path) != 0 || entry.FileInfo().IsDir() {
			continue
		}
		switch entry.Name {
		case "WordDocument":
			if document != nil || entry.Size < 32 || entry.Size > size {
				return ErrInvalid
			}
			document = entry
		case "0Table", "1Table":
			if entry.Size > 0 && entry.Size <= size {
				tables[entry.Name]++
			}
		}
	}
	if document == nil {
		return ErrInvalid
	}
	var header [12]byte
	if _, err := io.ReadFull(document, header[:]); err != nil ||
		binary.LittleEndian.Uint16(header[:]) != 0xa5ec || binary.LittleEndian.Uint16(header[2:]) < 0x00c1 {
		return ErrInvalid
	}
	flags := binary.LittleEndian.Uint16(header[10:])
	table := "0Table"
	if flags&0x0200 != 0 {
		table = "1Table"
	}
	if flags&0x8100 != 0 || tables[table] != 1 {
		return ErrInvalid
	}
	return nil
}
