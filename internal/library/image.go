package library

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	thumbWidth  = 720
	thumbHeight = 1440
	maxPixels   = 120_000_000 // 解开以后一个像素占 4 字节，再大内存吃不消
)

var errImage = errors.New("不是支持的图片，请用 JPG、PNG、WebP 或 GIF")

// readImage 看清类型和尺寸，做一张小图。按内容判断类型，不相信扩展名。
func readImage(path string) (mime string, w, h int, thumb []byte, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, 0, nil, err
	}
	defer f.Close()
	cfg, kind, err := image.DecodeConfig(f)
	if err != nil || mimes["image/"+kind] == "" {
		return "", 0, 0, nil, errImage
	}
	if cfg.Width*cfg.Height > maxPixels {
		return "", 0, 0, nil, errors.New("图片尺寸太大，请缩小后再传")
	}
	turn := 1
	if kind == "jpeg" {
		f.Seek(0, io.SeekStart)
		turn = orientation(f)
	}
	f.Seek(0, io.SeekStart)
	src, _, err := image.Decode(f)
	if err != nil {
		return "", 0, 0, nil, errors.New("图片已损坏，打不开")
	}
	b := src.Bounds()
	w, h = b.Dx(), b.Dy()
	if turn >= 5 { // 横竖对调的
		w, h = h, w
	}
	tw, th := fit(w, h)
	sw, sh := tw, th
	if turn >= 5 {
		sw, sh = th, tw
	}
	small := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src) // JPEG 没有透明，垫白底
	draw.CatmullRom.Scale(small, small.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, upright(small, turn), &jpeg.Options{Quality: 82}); err != nil {
		return "", 0, 0, nil, err
	}
	return "image/" + kind, w, h, out.Bytes(), nil
}

// fit 是小图的尺寸：不放大，宽和高都不超过上限。
func fit(w, h int) (int, int) {
	scale := min(1, float64(thumbWidth)/float64(w), float64(thumbHeight)/float64(h))
	return max(1, int(float64(w)*scale+.5)), max(1, int(float64(h)*scale+.5))
}

// upright 按照片里记的方向转正。手机竖着拍的，文件里存的常是横的。
func upright(src *image.RGBA, turn int) image.Image {
	if turn <= 1 || turn > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if turn >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range h {
		for x := range w {
			var dx, dy int
			switch turn {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			dst.SetRGBA(dx, dy, src.RGBAAt(x, y))
		}
	}
	return dst
}

// orientation 从 JPEG 的 EXIF 里读方向，1 到 8。没有、读不懂都当成 1（不用转）。
func orientation(r io.Reader) int {
	head := make([]byte, 256<<10)
	n, _ := io.ReadFull(r, head)
	head = head[:n]
	for i := 2; i+4 <= len(head) && head[i] == 0xff; {
		size := int(binary.BigEndian.Uint16(head[i+2:]))
		seg := head[min(i+4, len(head)):min(i+2+size, len(head))]
		if head[i+1] == 0xe1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return exifTurn(seg[6:])
		}
		if head[i+1] == 0xda || size < 2 {
			break
		}
		i += 2 + size
	}
	return 1
}

func exifTurn(b []byte) int {
	var order binary.ByteOrder = binary.LittleEndian
	if string(b[:2]) == "MM" {
		order = binary.BigEndian
	}
	at := int(order.Uint32(b[4:]))
	if at < 8 || at+2 > len(b) {
		return 1
	}
	for i := range int(order.Uint16(b[at:])) {
		e := at + 2 + i*12
		if e+12 > len(b) {
			return 1
		}
		if order.Uint16(b[e:]) == 0x0112 {
			if t := int(order.Uint16(b[e+8:])); t >= 1 && t <= 8 {
				return t
			}
		}
	}
	return 1
}

// TypeOf 按内容认一个原图或音频的类型。资料里写的是上传的人说的，不能信。
func TypeOf(path string) string {
	in, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer in.Close()
	if _, kind, err := image.DecodeConfig(in); err == nil && mimes["image/"+kind] != "" {
		return "image/" + kind
	}
	head := make([]byte, 16)
	in.Seek(0, io.SeekStart)
	io.ReadFull(in, head)
	if mime := sniffAudio(head); mime != "" {
		return mime
	}
	return "application/octet-stream"
}

// sniffAudio 按文件开头判断音频类型。
func sniffAudio(b []byte) string {
	has := func(at int, s string) bool { return len(b) >= at+len(s) && string(b[at:at+len(s)]) == s }
	switch {
	case has(0, "RIFF") && has(8, "WAVE"):
		return "audio/wav"
	case has(0, "OggS"):
		return "audio/ogg"
	case has(0, "fLaC"):
		return "audio/flac"
	case has(4, "ftyp"):
		return "audio/mp4"
	case has(0, "ID3"):
		return "audio/mpeg"
	case len(b) > 1 && b[0] == 0xff && b[1]&0xf6 == 0xf0:
		return "audio/aac"
	case len(b) > 1 && b[0] == 0xff && b[1]&0xe0 == 0xe0:
		return "audio/mpeg"
	}
	return ""
}
