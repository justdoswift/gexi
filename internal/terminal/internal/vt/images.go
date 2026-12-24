package vt

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	"image/png"
)

// SetImageLimit sets how many bytes the images may take.
func (t *Terminal) SetImageLimit(n uint64) {
	if t == nil || t.h == 0 {
		return
	}
	enter()
	bvSetImageLimit(t.h, n)
}

// ImageGeneration returns the generation of an image.
func (t *Terminal) ImageGeneration(id uint32) uint64 {
	if t == nil || t.h == 0 {
		return 0
	}
	enter()
	return bvImageGen(t.h, id)
}

// Image returns an image, its pixels copied.
func (t *Terminal) Image(id uint32) (Image, bool) {
	if t == nil || t.h == 0 {
		return Image{}, false
	}
	var hdr [32]byte
	enter()
	if bvImageInfo(t.h, id, &hdr[0], 32) != 1 {
		return Image{}, false
	}
	format := binary.LittleEndian.Uint32(hdr[0:])
	w := int(binary.LittleEndian.Uint32(hdr[4:]))
	h := int(binary.LittleEndian.Uint32(hdr[8:]))
	gen := binary.LittleEndian.Uint64(hdr[16:])
	dlen := binary.LittleEndian.Uint64(hdr[24:])
	buf := make([]byte, dlen)
	for {
		enter()
		n := bvImageData(t.h, id, ptrOf(buf), uintptr(len(buf)))
		if n < 0 {
			buf = make([]byte, int(-n))
			continue
		}
		if n == 0 {
			return Image{}, false
		}
		buf = buf[:n]
		break
	}
	switch format {
	case 0:
		return Image{ID: id, Width: w, Height: h, Format: ImageRGB, Pixels: buf, Generation: gen}, true
	case 1:
		return Image{ID: id, Width: w, Height: h, Format: ImageRGBA, Pixels: buf, Generation: gen}, true
	case 2:
		img, err := png.Decode(bytes.NewReader(buf))
		if err != nil {
			return Image{}, false
		}
		b := img.Bounds()
		out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
		return Image{ID: id, Width: b.Dx(), Height: b.Dy(), Format: ImageRGBA, Pixels: out.Pix, Generation: gen}, true
	}
	return Image{}, false
}

// Placements calls fn with each placement of the screen that shows.
func (t *Terminal) Placements(fn func(Placement)) {
	if t == nil || t.h == 0 || fn == nil {
		return
	}
	var buf []byte
	var n int64
	for {
		enter()
		n = bvPlacements(t.h, ptrOf(buf), uintptr(len(buf)))
		if n < 0 {
			buf = make([]byte, int(-n))
			continue
		}
		break
	}
	const stride = 128
	for i := int64(0); i < n; i++ {
		off := int(i) * stride
		if off+stride > len(buf) {
			break
		}
		b := buf[off:]
		u32 := func(o int) uint32 { return binary.LittleEndian.Uint32(b[o:]) }
		i32 := func(o int) int { return int(int32(u32(o))) }
		flags := u32(8)
		fn(Placement{
			ImageID:     u32(0),
			ID:          u32(4),
			Virtual:     flags&1 != 0,
			Visible:     flags&2 != 0,
			Col:         i32(12),
			Row:         i32(16),
			XOffset:     i32(20),
			YOffset:     i32(24),
			Width:       i32(28),
			Height:      i32(32),
			Cols:        i32(36),
			Rows:        i32(40),
			SrcX:        i32(44),
			SrcY:        i32(48),
			SrcW:        i32(52),
			SrcH:        i32(56),
			Z:           int32(u32(60)),
			ParamCols:   i32(64),
			ParamRows:   i32(68),
			ParamSrcX:   i32(72),
			ParamSrcY:   i32(76),
			ParamSrcW:   i32(80),
			ParamSrcH:   i32(84),
		})
	}
}
