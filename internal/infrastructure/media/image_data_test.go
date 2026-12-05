package media

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func encodePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pngWithHeaderSize is a 1x1 PNG whose header claims width x height pixels (the IHDR
// CRC recomputed), as a small file announcing a huge image would.
func pngWithHeaderSize(t *testing.T, width, height uint32) []byte {
	t.Helper()
	raw := encodePNG(t, 1, 1)
	// 8-byte signature, then IHDR: length(4) "IHDR"(4) width(4) height(4) ... CRC.
	binary.BigEndian.PutUint32(raw[16:20], width)
	binary.BigEndian.PutUint32(raw[20:24], height)
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func dataURL(mime string, raw []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestParseImageDataURLAnchored(t *testing.T) {
	pngBytes := encodePNG(t, 2, 2)
	mime, raw, err := ParseImageDataURL(dataURL("image/png", pngBytes))
	if err != nil || mime != MIMEPNG || !bytes.Equal(raw, pngBytes) {
		t.Fatalf("valid png: %q, %v", mime, err)
	}
	for _, data := range []string{
		"junk " + dataURL("image/png", pngBytes),
		"data:text/html;base64,PHNjcmlwdD4=" + dataURL("image/png", pngBytes),
		"data:text/plain;base64,data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
		"data:image/svg+xml;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte("<svg/>")),
		"data:image/bmp;base64," + base64.StdEncoding.EncodeToString(pngBytes),
		"data:image/png," + string(pngBytes),
		"data:image/png;base64,!!!not-base64!!!",
		"data:image/png;base64,",
	} {
		if _, _, err := ParseImageDataURL(data); !errors.Is(err, ErrInvalidImage) {
			t.Errorf("%.60q: err = %v, want ErrInvalidImage", data, err)
		}
	}
	// The declared aliases map to one type.
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if mime, _, err := ParseImageDataURL(dataURL("image/jpg", jpg.Bytes())); err != nil || mime != MIMEJPEG {
		t.Errorf("image/jpg: %q, %v", mime, err)
	}
	ico := []byte{0, 0, 1, 0, 1, 0, 16, 16, 0, 0, 1, 0, 32, 0, 0, 0, 0, 0, 22, 0, 0, 0}
	if mime, _, err := ParseImageDataURL(dataURL("image/vnd.microsoft.icon", ico)); err != nil || mime != MIMEICO {
		t.Errorf("vnd.microsoft.icon: %q, %v", mime, err)
	}
	if mime, _, err := ParseImageDataURL(dataURL("image/svg+xml", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`))); err != nil || mime != MIMESVG {
		t.Errorf("svg: %q, %v", mime, err)
	}
}

func TestImageMagicMismatchRejected(t *testing.T) {
	pngBytes := encodePNG(t, 2, 2)
	for _, c := range []struct {
		mime string
		raw  []byte
	}{
		{"image/jpeg", pngBytes},
		{"image/x-icon", pngBytes},
		{"image/webp", pngBytes},
		{"image/png", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")},
		{"image/svg+xml", pngBytes},
		{"image/svg+xml", []byte("<html><body><script>alert(1)</script></body></html>")},
		{"image/png", []byte("<script>alert(1)</script>")},
	} {
		if _, _, err := ParseImageDataURL(dataURL(c.mime, c.raw)); !errors.Is(err, ErrInvalidImage) {
			t.Errorf("%s with %.20q: err = %v, want ErrInvalidImage", c.mime, c.raw, err)
		}
	}
}

func TestImageSizeCapRejected(t *testing.T) {
	big := make([]byte, MaxImageBytes+1)
	copy(big, encodePNG(t, 1, 1))
	if _, _, err := ParseImageDataURL(dataURL("image/png", big)); !errors.Is(err, ErrInvalidImage) {
		t.Errorf("over %d bytes: err = %v", MaxImageBytes, err)
	}
	if _, err := CheckDownloadedImage(big); !errors.Is(err, ErrInvalidImage) {
		t.Errorf("download over %d bytes: err = %v", MaxImageBytes, err)
	}
}

// A small file announcing too many pixels is refused before any decode (A12-11).
func TestImageDimensionCapRejected(t *testing.T) {
	for _, size := range [][2]uint32{{MaxImageSide + 1, 1}, {1, MaxImageSide + 1}, {7000, 7000}} {
		raw := pngWithHeaderSize(t, size[0], size[1])
		if _, _, err := ParseImageDataURL(dataURL("image/png", raw)); !errors.Is(err, ErrInvalidImage) {
			t.Errorf("%dx%d: err = %v, want ErrInvalidImage", size[0], size[1], err)
		}
		if _, err := CheckDownloadedImage(raw); !errors.Is(err, ErrInvalidImage) {
			t.Errorf("download %dx%d: err = %v", size[0], size[1], err)
		}
	}
	if _, _, err := ParseImageDataURL(dataURL("image/png", pngWithHeaderSize(t, 6000, 6000))); err != nil {
		t.Errorf("6000x6000 (36 MP) header refused: %v", err)
	}
}

func TestSanitizeSVGStripsActiveContent(t *testing.T) {
	input := `<?xml version="1.0"?>
<!DOCTYPE svg [<!ENTITY x "y">]>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 64 64" onload="alert(1)">
  <!-- comment -->
  <script>alert(2)</script>
  <SCRIPT>alert(3)</SCRIPT>
  <foreignObject><div xmlns="http://www.w3.org/1999/xhtml"><script>alert(4)</script></div></foreignObject>
  <rect width="64" height="64" fill="red" onclick="alert(5)" OnMouseOver="alert(6)"/>
  <a xlink:href="javascript:alert(7)"><circle r="4" fill="url(#g)"/></a>
  <use href="https://evil.example/x.svg#a"/>
  <use xlink:href="#ok"/>
  <image href="data:image/png;base64,iVBORw0KGgo="/>
  <image href="data:text/html;base64,PHNjcmlwdD4="/>
  <image href="&#106;avascript:alert(8)"/>
  <rect fill="url(https://evil.example/track)" stroke="url('#grad')"/>
  <rect style="fill:red"/>
  <rect style="background:url(//evil.example/x)"/>
  <rect style="fill:\72 ed"/>
  <style>@import url(https://evil.example/a.css);</style>
  <style>.a{fill:blue}</style>
  <set attributeName="href" to="javascript:alert(9)"/>
  <animate attributeName="href" values="javascript:alert(10)"/>
  <switch><foreignObject/><g id="art"><path d="M0 0h1"/></g></switch>
</svg>`
	out, err := SanitizeSVG([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, banned := range []string{
		"script", "SCRIPT", "foreignObject", "onload", "onclick", "OnMouseOver", "javascript", "alert",
		"evil.example", "data:text/html", "@import", "<set", "<animate", "<a ", "<!--", "<!DOCTYPE", "<?xml",
		`\72`,
	} {
		if strings.Contains(got, banned) {
			t.Errorf("sanitised SVG still contains %q:\n%s", banned, got)
		}
	}
	for _, kept := range []string{
		`viewBox="0 0 64 64"`, `fill="red"`, `fill="url(#g)"`, `xlink:href="#ok"`,
		`href="data:image/png;base64,iVBORw0KGgo="`, `stroke="url('#grad')"`,
		`style="fill:red"`, `.a{fill:blue}`, `<g id="art"><path d="M0 0h1"></path></g>`, `<circle r="4"`,
	} {
		if !strings.Contains(got, kept) {
			t.Errorf("sanitised SVG lost %q:\n%s", kept, got)
		}
	}
}

// Attribute names keep their case: an HTML tokenizer would lower viewBox and break
// scaling.
func TestSanitizeSVGKeepsViewBox(t *testing.T) {
	input := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 20" preserveAspectRatio="xMidYMid meet"><linearGradient id="g" gradientUnits="userSpaceOnUse"><stop offset="0"/></linearGradient><clipPath id="c"><rect width="1" height="1"/></clipPath><textPath href="#p">x</textPath></svg>`
	out, err := SanitizeSVG([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{`viewBox="0 0 10 20"`, `preserveAspectRatio="xMidYMid meet"`, "<linearGradient", `gradientUnits="userSpaceOnUse"`, "<clipPath", "<textPath"} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("lost %q:\n%s", kept, out)
		}
	}
	if !hasSVGRoot(out) {
		t.Error("sanitised output no longer has an svg root")
	}
	if _, err := SanitizeSVG([]byte(`<html><svg/></html>`)); err == nil {
		t.Error("a non-svg root was accepted")
	}
}
