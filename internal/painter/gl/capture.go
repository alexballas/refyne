package gl

import (
	"image"
	"image/color"

	fyne "github.com/alexballas/refyne/v2"
)

type captureImage struct {
	pix           []uint8
	width, height int
}

func (c *captureImage) ColorModel() color.Model {
	return color.RGBAModel
}

func (c *captureImage) Bounds() image.Rectangle {
	return image.Rect(0, 0, c.width, c.height)
}

func (c *captureImage) At(x, y int) color.Color {
	start := ((c.height-y-1)*c.width + x) * 4
	return color.RGBA{R: c.pix[start], G: c.pix[start+1], B: c.pix[start+2], A: c.pix[start+3]}
}

func (p *painter) Capture(c fyne.Canvas) image.Image {
	return p.capture(c, front, false)
}

// CaptureBack returns the frame just painted into the back buffer. Unlike
// Capture, which reads the front buffer, whose contents after a buffer swap
// are undefined on many drivers and compositors (garbage colours on Windows
// and macOS), it gives the canvas as drawn. Blending leaves the alpha channel
// of an opaque window below 1 where translucent content was drawn, so it is
// reported opaque unless the window itself is transparent.
func (p *painter) CaptureBack(c fyne.Canvas) image.Image {
	return p.capture(c, back, !p.transparentBackground && !p.preserveAlpha)
}

func (p *painter) capture(c fyne.Canvas, buffer uint32, opaque bool) image.Image {
	pos := fyne.NewPos(c.Size().Width, c.Size().Height)
	width, height := c.PixelCoordinateForPosition(pos)
	pixels := make([]uint8, width*height*4)

	p.contextProvider.RunWithContext(func() {
		p.ctx.ReadBuffer(buffer)
		p.logError()
		p.ctx.ReadPixels(0, 0, width, height, colorFormatRGBA, unsignedByte, pixels)
		p.logError()
	})
	if opaque {
		for i := 3; i < len(pixels); i += 4 {
			pixels[i] = 0xff
		}
	}

	return &captureImage{
		pix:    pixels,
		width:  width,
		height: height,
	}
}
