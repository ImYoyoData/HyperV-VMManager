package hyperv

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestRGB565ToPNG(t *testing.T) {
	// 2×2：红、绿、蓝、白，均为低字节在前的 RGB565。
	raw := []byte{
		0x00, 0xF8, // 红 0xF800
		0xE0, 0x07, // 绿 0x07E0
		0x1F, 0x00, // 蓝 0x001F
		0xFF, 0xFF, // 白 0xFFFF
	}
	data, err := rgb565ToPNG(raw, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 2, 2) {
		t.Fatalf("尺寸不对: %v", img.Bounds())
	}
	cases := []struct {
		x, y int
		want [3]uint8
	}{
		{0, 0, [3]uint8{255, 0, 0}},
		{1, 0, [3]uint8{0, 255, 0}},
		{0, 1, [3]uint8{0, 0, 255}},
		{1, 1, [3]uint8{255, 255, 255}},
	}
	for _, item := range cases {
		r, g, b, _ := img.At(item.x, item.y).RGBA()
		got := [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
		if got != item.want {
			t.Fatalf("像素 (%d,%d) 颜色不对: got %v want %v", item.x, item.y, got, item.want)
		}
	}
}

func TestRGB565RejectsShortData(t *testing.T) {
	if _, err := rgb565ToPNG([]byte{0, 0}, 2, 2); err == nil {
		t.Fatal("数据不足时应返回错误")
	}
}
