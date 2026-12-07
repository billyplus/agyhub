package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
)

var (
	iconOnce    sync.Once
	appIconPNG  []byte
	trayIconPNG []byte
)

// AppIconPNG returns the cached 128x128 PNG application icon.
func AppIconPNG() []byte {
	iconOnce.Do(initIcons)
	return appIconPNG
}

// TrayIconPNG returns the cached 32x32 PNG system tray icon.
func TrayIconPNG() []byte {
	iconOnce.Do(initIcons)
	return trayIconPNG
}

func initIcons() {
	appIconPNG = renderAgyHubIcon(128)
	trayIconPNG = renderAgyHubIcon(32)
}

func renderAgyHubIcon(size int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fSize := float64(size)
	center := (fSize - 1) / 2.0
	radius := fSize * 0.22
	half := fSize * 0.46

	// Tilt angle for the orbital ring.
	cosA := math.Cos(-0.55)
	sinA := math.Sin(-0.55)

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) - center
			dy := float64(y) - center

			// Signed distance to rounded square.
			qx := math.Abs(dx) - (half - radius)
			qy := math.Abs(dy) - (half - radius)
			outDist := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - radius
			if outDist > 1.0 {
				continue
			}
			alpha := clamp01(1.0 - outDist)

			// Indigo -> Violet diagonal gradient background.
			t := clamp01((float64(x) + float64(y)) / (2.0 * fSize))
			r := lerp(79, 124, t)
			g := lerp(70, 58, t)
			b := lerp(229, 237, t)

			// Center planet circle.
			distCenter := math.Hypot(dx, dy)
			planetR := fSize * 0.125
			planetCov := clamp01(planetR - distCenter + 0.8)

			// Tilted elliptical orbit ring.
			rx := dx*cosA - dy*sinA
			ry := dx*sinA + dy*cosA
			a := fSize * 0.34
			eb := fSize * 0.145
			// Approximate distance to ellipse boundary.
			ex := rx / a
			ey := ry / eb
			norm := math.Hypot(ex, ey)
			ringCov := 0.0
			if norm > 0.001 {
				grad := math.Hypot(rx/(a*a), ry/(eb*eb))
				distEllipse := math.Abs(norm-1.0) / (grad * norm)
				thickness := math.Max(1.3, fSize*0.042)
				ringCov = clamp01(thickness - distEllipse + 0.7)
			}

			// Orbiting satellite dot on top-right of tilted ellipse.
			satX := a*0.72*cosA + eb*0.69*sinA
			satY := -a*0.72*sinA + eb*0.69*cosA
			satDist := math.Hypot(dx-satX, dy-satY)
			satCov := clamp01(fSize*0.055 - satDist + 0.7)

			whiteCov := math.Max(planetCov, math.Max(ringCov, satCov))
			fr := lerp(r, 255, whiteCov)
			fg := lerp(g, 255, whiteCov)
			fb := lerp(b, 255, whiteCov)

			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(fr),
				G: uint8(fg),
				B: uint8(fb),
				A: uint8(alpha * 255),
			})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}
