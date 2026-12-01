package wordtext

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

// TestLegacyFilingFormEmbeddedProof 用途 验证制式旧 Word 附件正文的实勾选和图片锚点。
// 参数 t 为表四勾选使用云计算并嵌入合成图片的原件测试上下文。
// 返回值 无。
func TestLegacyFilingFormEmbeddedProof(t *testing.T) {
	fixture := os.Getenv("FILING_WORD_PICTURE_TEST_DOC")
	if fixture == "" {
		t.Skip("未提供含合成证明图片的旧版 Word 备案表")
	}
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	before, err := DOC(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(before, " "); !strings.Contains(text, "☑是") ||
		!strings.Contains(text, "□否 （若为否，则以下云计算应用场景补充信息无需填写）") {
		t.Fatal("表四实际勾选及未勾选项未按原位置保留")
	}
	for _, includeData := range []bool{false, true} {
		rows, pictures, err := DOCWithPictures(bytes.NewReader(raw), int64(len(raw)), includeData)
		if err != nil || !reflect.DeepEqual(rows, before) || len(pictures) != 1 {
			t.Fatalf("正文定位或图片数量错误：图片 %d，错误 %v", len(pictures), err)
		}
		proof := pictures[0]
		if proof.Paragraph < 2 || proof.Paragraph > len(rows) ||
			rows[proof.Paragraph-2] != "云平台的备案证明" ||
			!strings.HasPrefix(rows[proof.Paragraph-1], "附件_") ||
			proof.MIME != "image/png" || (len(proof.Data) != 0) != includeData {
			t.Fatalf("图片没有保留在云平台证明单元格，得到段 %d、类型 %s、数据 %d 字节",
				proof.Paragraph, proof.MIME, len(proof.Data))
		}
	}
}

// TestLegacyPictureAnchorFollowsBodyPositions 用途 保证仅正文可见锚点能定位到实际段落。
// 参数 t 为含代理对、域指令及控件数据的合成旧 Word 正文。
// 返回值 无。
func TestLegacyPictureAnchorFollowsBodyPositions(t *testing.T) {
	units := utf16.Encode([]rune("🙂\r\x13code\x01\x14值\x15\x01\a无\x01"))
	document := make([]byte, len(units)*2)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(document[i*2:], unit)
	}
	pieces := make([]byte, 16)
	binary.LittleEndian.PutUint32(pieces[4:], uint32(len(units)))
	properties := []byte{0x55, 0x08, 1, 0x03, 0x6a, 42, 0, 0, 0}
	control := append(bytes.Clone(properties), 6, 8, 1)
	runs := []characterRun{characterProperties(properties, nil, true),
		characterProperties(properties, nil, true), characterProperties(control, nil, true)}
	for i, cp := range []int{8, 12, 15} {
		runs[i].start, runs[i].end = cp*2, cp*2+2
	}
	refs := make(map[int]uint32)
	text, err := decodePieces(document, pieces, len(units), runs, refs)
	if err != nil {
		t.Fatal(err)
	}
	rows, anchors, err := wordParagraphs(text, refs)
	if err != nil || !reflect.DeepEqual(rows, []string{"🙂", "值", "无"}) ||
		!reflect.DeepEqual(anchors, []legacyPictureAnchor{{paragraph: 2, offset: 42}}) {
		t.Fatalf("段落或可见锚点错误：%q，%+v，%v", rows, anchors, err)
	}
}

// TestLegacyPicturesRequireEmbeddedShapeAndBlob 用途 区分内嵌图片、外链、OLE 对象及截断记录。
// 参数 t 为有界 PICF 和 OfficeArt 图像记录的测试上下文。
// 返回值 无。
func TestLegacyPicturesRequireEmbeddedShapeAndBlob(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	valid := legacyPICFFixture(raw.Bytes())
	linked := bytes.Clone(valid)
	binary.LittleEndian.PutUint16(linked[6:], 0x0066)
	object := bytes.Clone(valid)
	object[88] = 1 << 4
	unreadable := legacyPICFFixture([]byte("\x89PNG\r\n\x1a\n"))
	for _, fixture := range []struct {
		name string
		data []byte
		want []byte
		mime string
	}{
		{"embedded", valid, raw.Bytes(), "image/png"},
		{"unreadable", unreadable, nil, "image/png"},
		{"external", linked, nil, ""},
		{"OLE", object, nil, ""},
		{"truncated", valid[:len(valid)-1], nil, ""},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			anchors := []legacyPictureAnchor{{paragraph: 4, offset: 0}, {paragraph: 5, offset: 1 << 31}}
			pictures := embeddedLegacyPictures(fixture.data, anchors, true)
			if fixture.mime == "" {
				if len(pictures) != 0 {
					t.Fatalf("不应采纳未证实的图片锚点：%+v", pictures)
				}
				return
			}
			if len(pictures) != 1 || pictures[0].Paragraph != 4 || pictures[0].MIME != fixture.mime ||
				!bytes.Equal(pictures[0].Data, fixture.want) {
				t.Fatalf("图片锚点或可读数据错误：%+v", pictures)
			}
		})
	}
}

// legacyPICFFixture 用途 构建正文中直接内嵌 PNG 的 PICF 图形记录。
// 参数 raw 为该图形的 PNG 字节，可含明确标记但无法完整读取的内容。
// 返回值 独立的 PICF 数据及关联 OfficeArt 记录。
func legacyPICFFixture(raw []byte) []byte {
	record := func(flags, kind uint16, payload []byte) []byte {
		header := make([]byte, 8, len(payload)+8)
		binary.LittleEndian.PutUint16(header, flags)
		binary.LittleEndian.PutUint16(header[2:], kind)
		binary.LittleEndian.PutUint32(header[4:], uint32(len(payload)))
		return append(header, payload...)
	}
	shape := record(0x0f, 0xf004, record(0x04b2, 0xf00a, make([]byte, 8)))
	blip := record(0x6e00, 0xf01e, append(make([]byte, 17), raw...))
	header := make([]byte, 68)
	binary.LittleEndian.PutUint32(header, uint32(len(header)+len(shape)+len(blip)))
	binary.LittleEndian.PutUint16(header[4:], 68)
	binary.LittleEndian.PutUint16(header[6:], 0x0064)
	return append(append(header, shape...), blip...)
}
