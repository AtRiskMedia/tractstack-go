package media

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"regexp"
	"strings"

	// Decoders for image.DecodeConfig: png, jpeg and gif come from the standard
	// library, webp registers itself from chai2010/webp.
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	_ "github.com/chai2010/webp"
)

// Upload limits for one image.
const (
	MaxImageBytes      = 10 << 20 // decoded bytes
	MaxImageSide       = 12000    // pixels, either side
	MaxImageMegapixels = 40_000_000
)

// ErrInvalidImage is every refusal of uploaded or downloaded image data: an
// unsupported or mismatched type, too many bytes or too many pixels. Its message is
// the one clients see.
var ErrInvalidImage = errors.New("unsupported or invalid image data")

// Canonical image MIME types.
const (
	MIMEPNG  = "image/png"
	MIMEJPEG = "image/jpeg"
	MIMEGIF  = "image/gif"
	MIMEWebP = "image/webp"
	MIMESVG  = "image/svg+xml"
	MIMEICO  = "image/x-icon"
)

var imageDataURLPattern = regexp.MustCompile(`^data:(image/(png|jpeg|jpg|webp|gif|svg\+xml|x-icon|vnd\.microsoft\.icon));base64,`)

// ParseImageDataURL reads a base64 image data URL. The type comes only from the
// prefix at the start of the string. The decoded bytes must be that type (magic bytes;
// an SVG must parse as XML with an svg root), at most MaxImageBytes, and a raster
// image at most MaxImageSide pixels on a side and MaxImageMegapixels in all. It
// returns the canonical MIME type and the decoded bytes; every refusal wraps
// ErrInvalidImage.
func ParseImageDataURL(data string) (string, []byte, error) {
	match := imageDataURLPattern.FindStringSubmatch(data)
	if match == nil {
		return "", nil, fmt.Errorf("%w: not a supported image data URL", ErrInvalidImage)
	}
	encoded := data[len(match[0]):]
	if base64.StdEncoding.DecodedLen(len(encoded)) > MaxImageBytes+2 {
		return "", nil, fmt.Errorf("%w: more than %d bytes", ErrInvalidImage, MaxImageBytes)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", nil, fmt.Errorf("%w: bad base64", ErrInvalidImage)
	}
	mime := canonicalImageMIME(match[1])
	if err := checkImageBytes(mime, raw); err != nil {
		return "", nil, err
	}
	return mime, raw, nil
}

// CheckDownloadedImage checks downloaded bytes the way ParseImageDataURL checks an
// upload, taking the type from the bytes themselves. Only raster types (png, jpeg,
// gif, webp) are accepted. It returns the canonical MIME type.
func CheckDownloadedImage(raw []byte) (string, error) {
	mime := http.DetectContentType(raw)
	switch mime {
	case MIMEPNG, MIMEJPEG, MIMEGIF, MIMEWebP:
	default:
		return "", fmt.Errorf("%w: downloaded type %s", ErrInvalidImage, mime)
	}
	if err := checkImageBytes(mime, raw); err != nil {
		return "", err
	}
	return mime, nil
}

// ExtensionForMIME is the file extension (without the dot) for a canonical MIME type.
func ExtensionForMIME(mime string) string {
	switch mime {
	case MIMEPNG:
		return "png"
	case MIMEJPEG:
		return "jpg"
	case MIMEGIF:
		return "gif"
	case MIMEWebP:
		return "webp"
	case MIMESVG:
		return "svg"
	case MIMEICO:
		return "ico"
	}
	return ""
}

func canonicalImageMIME(declared string) string {
	switch declared {
	case "image/jpg":
		return MIMEJPEG
	case "image/vnd.microsoft.icon":
		return MIMEICO
	}
	return declared
}

func checkImageBytes(mime string, raw []byte) error {
	if len(raw) == 0 {
		return fmt.Errorf("%w: empty", ErrInvalidImage)
	}
	if len(raw) > MaxImageBytes {
		return fmt.Errorf("%w: more than %d bytes", ErrInvalidImage, MaxImageBytes)
	}
	if mime == MIMESVG {
		if !hasSVGRoot(raw) {
			return fmt.Errorf("%w: not an svg document", ErrInvalidImage)
		}
		return nil
	}
	if sniffed := http.DetectContentType(raw); sniffed != mime {
		return fmt.Errorf("%w: declared %s, content is %s", ErrInvalidImage, mime, sniffed)
	}
	if mime == MIMEICO {
		// No decoder is registered for ICO, and ICO files are never decoded.
		return nil
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("%w: unreadable %s header", ErrInvalidImage, mime)
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > MaxImageSide || config.Height > MaxImageSide ||
		int64(config.Width)*int64(config.Height) > MaxImageMegapixels {
		return fmt.Errorf("%w: %dx%d pixels", ErrInvalidImage, config.Width, config.Height)
	}
	return nil
}

// hasSVGRoot reports whether raw parses as XML whose first element is svg.
func hasSVGRoot(raw []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	decoder.Strict = true
	for {
		token, err := decoder.RawToken()
		if err != nil {
			return false
		}
		if start, ok := token.(xml.StartElement); ok {
			return start.Name.Local == "svg" && (start.Name.Space == "" || strings.EqualFold(start.Name.Space, "svg"))
		}
	}
}

// readAllLimited reads r and fails when more than max bytes arrive, so a truncated
// body is never kept.
func readAllLimited(r io.Reader, max int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrInvalidImage, max)
	}
	return raw, nil
}
