package services

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // los avatares llegan como PNG o JPEG
)

// DecodeImage abre un PNG o JPEG sin superar side×side.
func DecodeImage(data []byte, side int) (image.Image, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" {
		return nil, ErrProtocol
	}
	if config.Width > side || config.Height > side || config.Width < 1 || config.Height < 1 {
		return nil, ErrProtocol
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrProtocol
	}
	return decoded, nil
}

// Fit reduce (o amplía) una imagen para que quepa en maxW×maxH sin deformarla,
// promediando cada caja de origen.
func Fit(src image.Image, maxW, maxH int) *image.RGBA {
	b := src.Bounds()
	ratio := min(float64(maxW)/float64(b.Dx()), float64(maxH)/float64(b.Dy()))
	w := max(int(float64(b.Dx())*ratio+0.5), 1)
	h := max(int(float64(b.Dy())*ratio+0.5), 1)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0 := b.Min.Y + y*b.Dy()/h
		y1 := max(b.Min.Y+(y+1)*b.Dy()/h, y0+1)
		for x := range w {
			x0 := b.Min.X + x*b.Dx()/w
			x1 := max(b.Min.X+(x+1)*b.Dx()/w, x0+1)
			var r, g, bl, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					// Como to_rgb8: el color sin premultiplicar y sin alfa.
					c := color.NRGBAModel.Convert(src.At(sx, sy)).(color.NRGBA)
					r, g, bl, n = r+uint64(c.R), g+uint64(c.G), bl+uint64(c.B), n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 255})
		}
	}
	return out
}

// EncodeJPEG codifica con la calidad pedida.
func EncodeJPEG(img image.Image, quality int) ([]byte, error) {
	var out bytes.Buffer
	if jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}) != nil {
		return nil, ErrProtocol
	}
	return out.Bytes(), nil
}
