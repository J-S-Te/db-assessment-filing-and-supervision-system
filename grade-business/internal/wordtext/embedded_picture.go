package wordtext

// EmbeddedPicture 保存原件内嵌图片所在的段号及可选的有界图像数据。
type EmbeddedPicture struct {
	Paragraph int
	MIME      string
	Data      []byte
}
