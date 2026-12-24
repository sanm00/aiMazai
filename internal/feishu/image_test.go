package feishu

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestInlineImage(t *testing.T) {
	for _, format := range []string{"jpeg", "png", "gif"} {
		var data bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		var err error
		switch format {
		case "jpeg":
			err = jpeg.Encode(&data, img, nil)
		case "png":
			err = png.Encode(&data, img)
		case "gif":
			err = gif.Encode(&data, img, nil)
		}
		if err != nil || !inlineImage(data.Bytes()) {
			t.Fatal(format, err)
		}
		if format == "gif" {
			data.Bytes()[6], data.Bytes()[7] = 0xd1, 0x07 // 2001 pixels
			if inlineImage(data.Bytes()) {
				t.Fatal("oversize GIF")
			}
		}
		if format == "png" {
			padded := make([]byte, maxImageBytes+1)
			copy(padded, data.Bytes())
			if !inlineImage(padded[:maxImageBytes]) || inlineImage(padded) {
				t.Fatal("image size boundary")
			}
		}
	}
	for _, invalid := range []string{"", "BM report of the project and notes", "GIF89a", "%PDF-1.7", "\x89PNG\r\n\x1a\n", "<svg/>"} {
		if inlineImage([]byte(invalid)) {
			t.Errorf("misclassified %q", invalid)
		}
	}
}
