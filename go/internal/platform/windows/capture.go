//go:build windows

package windows

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"unsafe"
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// captureWindow renders a window with PrintWindow, which also works when the
// window is covered by others; it falls back to copying the screen.
func captureWindow(h hwnd) (image.Image, error) {
	r := windowRect(h)
	w, ht := r.Right-r.Left, r.Bottom-r.Top
	if w <= 0 || ht <= 0 {
		return nil, fmt.Errorf("window has no area")
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return nil, fmt.Errorf("GetDC failed")
	}
	defer procReleaseDC.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	if mem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(mem)

	bi := bitmapInfoHeader{Width: w, Height: -ht, Planes: 1, BitCount: 32} // negative height: top-down rows
	bi.Size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return nil, fmt.Errorf("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(mem, bmp)
	defer procSelectObject.Call(mem, old)

	ok, _, _ := procPrintWindow.Call(uintptr(h), mem, pwRenderFull)
	pix := unsafe.Slice((*byte)(bits), int(w)*int(ht)*4)
	if ok == 0 || allBlack(pix) {
		const srcCopy = 0x00CC0020
		procBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(ht), screen, uintptr(r.Left), uintptr(r.Top), srcCopy)
	}
	img := image.NewNRGBA(image.Rect(0, 0, int(w), int(ht)))
	for i := 0; i+3 < len(pix); i += 4 { // BGRA -> RGBA, opaque
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = pix[i+2], pix[i+1], pix[i], 255
	}
	return img, nil
}

func allBlack(pix []byte) bool {
	step := len(pix)/4/512*4 + 4
	for i := 0; i+2 < len(pix); i += step {
		if pix[i]|pix[i+1]|pix[i+2] != 0 {
			return false
		}
	}
	return true
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
