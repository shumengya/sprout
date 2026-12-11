package file

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writePNG(t *testing.T, dir, name string, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		img.Set(x, 0, color.RGBA{R: uint8(x), A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 图片按文件头识别，扩展名不对也照样作为图片返回；在上限内时原样发送。
func TestReadReturnsImage(t *testing.T) {
	dir := t.TempDir()
	raw := writePNG(t, dir, "shot.dat", 4, 3)
	res, err := NewRead(dir).Run(context.Background(), json.RawMessage(`{"path":"shot.dat"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 || res.Images[0].MediaType != "image/png" {
		t.Fatalf("Images = %+v，应有一张 image/png", res.Images)
	}
	if res.Images[0].Data != base64.StdEncoding.EncodeToString(raw) {
		t.Error("上限内的图片应原样发送")
	}
	if !strings.Contains(res.Stdout, "已附在结果后") || strings.Contains(res.Stdout, "缩小") {
		t.Errorf("Stdout = %q", res.Stdout)
	}
}

// 超过长边上限的图片缩小后发送，并在文本里说明，模型才知道坐标不是原图的。
func TestReadScalesLargeImage(t *testing.T) {
	dir := t.TempDir()
	writePNG(t, dir, "wide.png", 2400, 10)
	res, err := NewRead(dir).Run(context.Background(), json.RawMessage(`{"path":"wide.png"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 {
		t.Fatalf("Images = %d 张", len(res.Images))
	}
	data, _ := base64.StdEncoding.DecodeString(res.Images[0].Data)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 2000 {
		t.Errorf("缩小后宽 %d，应为 2000", cfg.Width)
	}
	if !strings.Contains(res.Stdout, "已等比缩小") {
		t.Errorf("缩小过应在结果里说明: %q", res.Stdout)
	}
}

// media 不支持的图片格式报出支持哪些格式，而不是笼统地说二进制。
func TestReadRejectsUnsupportedImage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.bmp"), append([]byte("BM"), make([]byte, 64)...), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := NewRead(dir).Run(context.Background(), json.RawMessage(`{"path":"a.bmp"}`))
	if err == nil || !strings.Contains(err.Error(), "png / jpeg / gif / webp") {
		t.Errorf("应提示支持的格式，得到 %v", err)
	}
}
