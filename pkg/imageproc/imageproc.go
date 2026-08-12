// Package imageproc applies image transformations. It takes bytes in and
// returns bytes out, and knows nothing about HTTP, S3 or the database.
package imageproc

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"strings"

	"github.com/disintegration/imaging"

	// Registers the WebP decoder so WebP sources can be read.
	// There is no pure-Go WebP encoder, so WebP is not a valid target format.
	_ "golang.org/x/image/webp"
)

// MaxPixels caps the decoded bitmap size. A small compressed file can expand
// into an enormous bitmap (width * height * 4 bytes), so the file-size limit
// on upload is not enough on its own.
const MaxPixels = 50_000_000

type ResizeOpts struct {
	Width  *int `json:"width"`
	Height *int `json:"height"`
}

type CropOpts struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	X      int `json:"x"`
	Y      int `json:"y"`
}

type FilterOpts struct {
	Grayscale bool `json:"grayscale"`
	Sepia     bool `json:"sepia"`
}

// WatermarkOpts overlays another of the caller's images. ImageId identifies it;
// the caller resolves that to bytes and passes them to Apply.
type WatermarkOpts struct {
	ImageId  int      `json:"image_id"`
	Position string   `json:"position"`
	Opacity  *float64 `json:"opacity"`
}

// Transformations uses pointers for optional groups so an absent key is
// distinguishable from a zero value ("rotate": 0 means do not rotate,
// no "rotate" key at all means the same, but "resize": {"width": 0} is invalid
// rather than ignored).
type Transformations struct {
	Resize    *ResizeOpts    `json:"resize"`
	Crop      *CropOpts      `json:"crop"`
	Rotate    *float64       `json:"rotate"`
	Format    *string        `json:"format"`
	Filters   *FilterOpts    `json:"filters"`
	Flip      bool           `json:"flip"`    // vertical, top to bottom
	Mirror    bool           `json:"mirror"`  // horizontal, left to right
	Quality   *int           `json:"quality"` // JPEG compression, 1-100
	Watermark *WatermarkOpts `json:"watermark"`
}

// Result describes the encoded output of Apply.
type Result struct {
	Data        []byte
	ContentType string
	Ext         string
}

type targetFormat struct {
	format      imaging.Format
	contentType string
	ext         string
}

var supportedFormats = map[string]targetFormat{
	"jpeg": {imaging.JPEG, "image/jpeg", ".jpg"},
	"jpg":  {imaging.JPEG, "image/jpeg", ".jpg"},
	"png":  {imaging.PNG, "image/png", ".png"},
}

var watermarkPositions = map[string]struct{ x, y float64 }{
	"top-left":     {0.02, 0.02},
	"top-right":    {0.98, 0.02},
	"bottom-left":  {0.02, 0.98},
	"bottom-right": {0.98, 0.98},
	"center":       {0.5, 0.5},
}

// IsEmpty reports whether the request asks for no work at all.
func (t Transformations) IsEmpty() bool {
	return t.Resize == nil && t.Crop == nil && t.Rotate == nil &&
		t.Format == nil && t.Quality == nil && t.Watermark == nil &&
		!t.Flip && !t.Mirror &&
		(t.Filters == nil || (!t.Filters.Grayscale && !t.Filters.Sepia))
}

// Validate checks everything that can be checked without decoding the image.
// Crop bounds depend on the source dimensions and are checked in Apply.
func (t Transformations) Validate() error {
	if t.IsEmpty() {
		return errors.New("no transformations requested")
	}
	if t.Resize != nil {
		if t.Resize.Width == nil && t.Resize.Height == nil {
			return errors.New("resize requires width or height")
		}
		if t.Resize.Width != nil && *t.Resize.Width <= 0 {
			return errors.New("resize width must be greater than zero")
		}
		if t.Resize.Height != nil && *t.Resize.Height <= 0 {
			return errors.New("resize height must be greater than zero")
		}
	}
	if t.Crop != nil {
		if t.Crop.Width <= 0 || t.Crop.Height <= 0 {
			return errors.New("crop width and height must be greater than zero")
		}
		if t.Crop.X < 0 || t.Crop.Y < 0 {
			return errors.New("crop x and y must not be negative")
		}
	}
	if t.Format != nil {
		if _, ok := supportedFormats[strings.ToLower(*t.Format)]; !ok {
			return fmt.Errorf("unsupported format %q: use jpeg or png", *t.Format)
		}
	}
	if t.Quality != nil && (*t.Quality < 1 || *t.Quality > 100) {
		return errors.New("quality must be between 1 and 100")
	}
	if t.Watermark != nil {
		if t.Watermark.ImageId <= 0 {
			return errors.New("watermark requires an image_id")
		}
		if _, ok := watermarkPositions[strings.ToLower(t.Watermark.Position)]; !ok {
			return errors.New("watermark position must be one of: top-left, top-right, bottom-left, bottom-right, center")
		}
		if t.Watermark.Opacity != nil && (*t.Watermark.Opacity <= 0 || *t.Watermark.Opacity > 1) {
			return errors.New("watermark opacity must be between 0 and 1")
		}
	}
	return nil
}

// Apply runs the transformations in a fixed order: crop, resize, rotate,
// filters, encode. The order matters — crop coordinates refer to the original
// image, and cropping first means less work for every later step.
// watermark may be nil; it is required only when t.Watermark is set.
func Apply(src io.Reader, currentContentType string, t Transformations, watermark io.Reader) (*Result, error) {
	img, err := decode(src)
	if err != nil {
		return nil, err
	}

	if t.Crop != nil {
		bounds := img.Bounds()
		rect := image.Rect(
			bounds.Min.X+t.Crop.X,
			bounds.Min.Y+t.Crop.Y,
			bounds.Min.X+t.Crop.X+t.Crop.Width,
			bounds.Min.Y+t.Crop.Y+t.Crop.Height,
		)
		if !rect.In(bounds) {
			return nil, fmt.Errorf("crop rectangle is outside the image bounds (%dx%d)",
				bounds.Dx(), bounds.Dy())
		}
		img = imaging.Crop(img, rect)
	}

	if t.Resize != nil {
		// imaging treats a zero dimension as "preserve the aspect ratio".
		width, height := 0, 0
		if t.Resize.Width != nil {
			width = *t.Resize.Width
		}
		if t.Resize.Height != nil {
			height = *t.Resize.Height
		}
		img = imaging.Resize(img, width, height, imaging.Lanczos)
	}

	if t.Rotate != nil && *t.Rotate != 0 {
		// White background: the exposed corners of a rotation have no source
		// pixels, and transparency would encode as black in JPEG.
		img = imaging.Rotate(img, *t.Rotate, color.White)
	}

	if t.Flip {
		img = imaging.FlipV(img)
	}
	if t.Mirror {
		img = imaging.FlipH(img)
	}

	if t.Filters != nil {
		if t.Filters.Grayscale {
			img = imaging.Grayscale(img)
		}
		if t.Filters.Sepia {
			img = applySepia(img)
		}
	}

	// Watermark last, so it is not rotated, filtered or resized with the base.
	if t.Watermark != nil {
		if watermark == nil {
			return nil, errors.New("watermark image was not provided")
		}
		img, err = applyWatermark(img, watermark, *t.Watermark)
		if err != nil {
			return nil, err
		}
	}

	target, err := resolveFormat(currentContentType, t.Format)
	if err != nil {
		return nil, err
	}

	var encodeOpts []imaging.EncodeOption
	if t.Quality != nil && target.format == imaging.JPEG {
		encodeOpts = append(encodeOpts, imaging.JPEGQuality(*t.Quality))
	}

	var buf bytes.Buffer
	if err := imaging.Encode(&buf, img, target.format, encodeOpts...); err != nil {
		return nil, fmt.Errorf("encode image: %w", err)
	}

	return &Result{
		Data:        buf.Bytes(),
		ContentType: target.contentType,
		Ext:         target.ext,
	}, nil
}

func decode(src io.Reader) (image.Image, error) {
	// DecodeConfig reads only the header, so oversized images are rejected
	// before allocating the full bitmap.
	var head bytes.Buffer
	cfg, _, err := image.DecodeConfig(io.TeeReader(src, &head))
	if err != nil {
		return nil, fmt.Errorf("read image header: %w", err)
	}
	if cfg.Width*cfg.Height > MaxPixels {
		return nil, fmt.Errorf("image is too large to process (%dx%d)", cfg.Width, cfg.Height)
	}

	img, err := imaging.Decode(io.MultiReader(&head, src), imaging.AutoOrientation(true))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}
	return img, nil
}

// resolveFormat picks the output format: the requested one, or the source's
// own format when no conversion was asked for.
func resolveFormat(currentContentType string, requested *string) (targetFormat, error) {
	if requested != nil {
		target, ok := supportedFormats[strings.ToLower(*requested)]
		if !ok {
			return targetFormat{}, fmt.Errorf("unsupported format %q: use jpeg or png", *requested)
		}
		return target, nil
	}

	switch currentContentType {
	case "image/jpeg":
		return supportedFormats["jpeg"], nil
	case "image/png":
		return supportedFormats["png"], nil
	default:
		// WebP and anything else can be decoded but not written back out,
		// so the caller must choose a target format explicitly.
		return targetFormat{}, fmt.Errorf(
			"cannot write %s: specify a target format of jpeg or png", currentContentType)
	}
}

// applyWatermark overlays mark on base at the requested position. The mark is
// scaled down if it would not fit, so a large watermark cannot hide the image.
func applyWatermark(base image.Image, mark io.Reader, opts WatermarkOpts) (image.Image, error) {
	markImg, err := decode(mark)
	if err != nil {
		return nil, fmt.Errorf("decode watermark: %w", err)
	}

	maxW := base.Bounds().Dx() / 3
	maxH := base.Bounds().Dy() / 3
	if markImg.Bounds().Dx() > maxW || markImg.Bounds().Dy() > maxH {
		markImg = imaging.Fit(markImg, maxW, maxH, imaging.Lanczos)
	}

	opacity := 1.0
	if opts.Opacity != nil {
		opacity = *opts.Opacity
	}

	// Anchor fractions are converted to a top-left pixel offset, then clamped
	// so the mark always lands fully inside the base image.
	anchor := watermarkPositions[strings.ToLower(opts.Position)]
	x := int(anchor.x*float64(base.Bounds().Dx())) - int(anchor.x*float64(markImg.Bounds().Dx()))
	y := int(anchor.y*float64(base.Bounds().Dy())) - int(anchor.y*float64(markImg.Bounds().Dy()))

	return imaging.Overlay(base, markImg, image.Pt(x, y), opacity), nil
}

// applySepia runs the standard sepia colour matrix over every pixel.
func applySepia(img image.Image) image.Image {
	return imaging.AdjustFunc(img, func(c color.NRGBA) color.NRGBA {
		r, g, b := float64(c.R), float64(c.G), float64(c.B)
		return color.NRGBA{
			R: clamp(0.393*r + 0.769*g + 0.189*b),
			G: clamp(0.349*r + 0.686*g + 0.168*b),
			B: clamp(0.272*r + 0.534*g + 0.131*b),
			A: c.A,
		}
	})
}

func clamp(v float64) uint8 {
	if v > 255 {
		return 255
	}
	if v < 0 {
		return 0
	}
	return uint8(v)
}
