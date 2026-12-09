// Package media provides image processing utilities
package media

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/chai2010/webp"
	"github.com/disintegration/imaging"
)

// ImageProcessor handles image processing operations for a specific tenant
type ImageProcessor struct {
	basePath string // Defaults to ~/t8k-go-server/config/{tenantId}/media
}

// NewImageProcessor creates a new ImageProcessor instance
func NewImageProcessor(basePath string) *ImageProcessor {
	return &ImageProcessor{
		basePath: basePath,
	}
}

// WriteImageFile writes checked image bytes (from ParseImageDataURL or
// CheckDownloadedImage) to targetDir/filename and returns the full path. An SVG is
// sanitised first (SanitizeSVG); one that does not parse is refused with
// ErrInvalidImage.
func WriteImageFile(targetDir, filename, mime string, raw []byte) (string, error) {
	if mime == MIMESVG {
		clean, err := SanitizeSVG(raw)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidImage, err)
		}
		raw = clean
	}
	fullPath := filepath.Join(targetDir, filename)
	if err := os.WriteFile(fullPath, raw, 0o644); err != nil {
		return "", fmt.Errorf("failed to write image file: %w", err)
	}
	return fullPath, nil
}

// ogNodeIDPattern is what an OG image's node id may look like: node ids are ULIDs, and
// the id becomes part of a file name under images/og and images/thumbs.
var ogNodeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// IsValidOGNodeID reports whether nodeID is safe to use in an OG image file name.
func IsValidOGNodeID(nodeID string) bool {
	return ogNodeIDPattern.MatchString(nodeID)
}

// DeleteOGImageAndThumbnails removes an OG image and its three thumbnails. The image
// must lie under images/og of this processor's media root; a legacy stored value of
// /images/og/<name> is read as /media/images/og/<name>. A missing media root means
// there is nothing to delete.
func (p *ImageProcessor) DeleteOGImageAndThumbnails(imagePath string) error {
	if imagePath == "" {
		return fmt.Errorf("empty image path")
	}
	if strings.HasPrefix(imagePath, "/images/og/") {
		imagePath = "/media" + imagePath
	}

	originalPath, err := utilities.ResolveMediaURL(p.basePath, imagePath, "images/og")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("refused OG image path: %w", err)
	}

	// Thumbnails are named after the original's base name, so they stay in this
	// media root's thumbs directory.
	filename := filepath.Base(originalPath)
	basename := filename
	if dotIndex := strings.LastIndex(filename, "."); dotIndex != -1 {
		basename = filename[:dotIndex]
	}
	if basename == "" || basename == "." || basename == ".." {
		return fmt.Errorf("refused OG image path: bad file name")
	}

	if err := os.Remove(originalPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove original image: %w", err)
	}

	// Remove thumbnails (1200px, 600px, 300px WebP)
	thumbsDir := filepath.Join(p.basePath, "images", "thumbs")
	thumbnailSizes := []string{"1200px", "600px", "300px"}

	for _, size := range thumbnailSizes {
		thumbPath := filepath.Join(thumbsDir, fmt.Sprintf("%s_%s.webp", basename, size))

		if err := os.Remove(thumbPath); err != nil && !os.IsNotExist(err) {
			fmt.Printf("Warning: failed to remove thumbnail %s: %v\n", thumbPath, err)
		}
	}

	return nil
}

// generateWebPThumbnails creates 1200px, 600px, and 300px WebP thumbnails
func (p *ImageProcessor) generateWebPThumbnails(originalPath, nodeID string, timestamp int64, thumbsDir string) ([]string, error) {
	// Open and decode the original image
	originalFile, err := os.Open(originalPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open original file: %w", err)
	}
	defer func() {
		if err := originalFile.Close(); err != nil {
			fmt.Printf("[ERROR] Failed to close original file: %v\n", err)
		}
	}()

	// Decode the image
	img, err := imaging.Decode(originalFile)
	if err != nil {
		return nil, fmt.Errorf("failed to decode image: %w", err)
	}

	// Extract base name for thumbnails
	basename := fmt.Sprintf("%s-%d", nodeID, timestamp)
	sizes := []int{1200, 600, 300}
	thumbnailPaths := make([]string, len(sizes))

	for i, width := range sizes {
		// Resize image maintaining aspect ratio
		resized := imaging.Resize(img, width, 0, imaging.Lanczos)

		// Create WebP filename
		thumbFilename := fmt.Sprintf("%s_%dpx.webp", basename, width)
		thumbPath := filepath.Join(thumbsDir, thumbFilename)

		// Save as WebP using webp library, NOT imaging.Save()
		err := webp.Save(thumbPath, resized, &webp.Options{Quality: 85})
		if err != nil {
			// Clean up any previously created thumbnails
			for j := range i {
				defer func() {
					if err := os.Remove(thumbnailPaths[j]); err != nil {
						fmt.Printf("[ERROR] Failed to remove original file: %v\n", err)
					}
				}()
			}
			return nil, fmt.Errorf("failed to save WebP thumbnail %s: %w", thumbFilename, err)
		}

		thumbnailPaths[i] = thumbPath
	}

	return thumbnailPaths, nil
}

// ProcessOGImageWithThumbnails handles OG image uploads for StoryFragments
// Saves original to /images/og/ and generates WebP thumbnails to /images/thumbs/
// Returns original path and thumbnail paths
func (p *ImageProcessor) ProcessOGImageWithThumbnails(data, nodeID string) (string, []string, error) {
	if data == "" {
		return "", nil, fmt.Errorf("empty base64 data")
	}

	// The type, size and pixel checks; every refusal wraps ErrInvalidImage.
	mime, raw, err := ParseImageDataURL(data)
	if err != nil {
		return "", nil, err
	}
	ext := ExtensionForMIME(mime)

	if !IsValidOGNodeID(nodeID) {
		return "", nil, fmt.Errorf("invalid OG image node id")
	}

	// Generate timestamped filename: {nodeID}-{timestamp}.{ext}
	timestamp := time.Now().UnixMilli()
	filename := fmt.Sprintf("%s-%d.%s", nodeID, timestamp, ext)

	// Create directories
	if err := os.MkdirAll(filepath.Join(p.basePath, "images", "og"), 0o755); err != nil {
		return "", nil, fmt.Errorf("failed to create og directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(p.basePath, "images", "thumbs"), 0o755); err != nil {
		return "", nil, fmt.Errorf("failed to create thumbs directory: %w", err)
	}

	// Resolve the final original path and the thumbnails directory under the media
	// root before writing anything.
	ogTarget, err := utilities.ResolveUnderRoot(p.basePath, filepath.Join("images", "og", filename))
	if err != nil {
		return "", nil, fmt.Errorf("refused OG image path: %w", err)
	}
	thumbsDir, err := utilities.ResolveUnderRoot(p.basePath, filepath.Join("images", "thumbs"))
	if err != nil {
		return "", nil, fmt.Errorf("refused OG thumbnails path: %w", err)
	}

	// Save original image to /images/og/
	originalPath, err := WriteImageFile(filepath.Dir(ogTarget), filepath.Base(ogTarget), mime, raw)
	if err != nil {
		return "", nil, fmt.Errorf("failed to save original image: %w", err)
	}

	// Generate WebP thumbnails (1200px, 600px, 300px)
	thumbnailPaths, err := p.generateWebPThumbnails(originalPath, nodeID, timestamp, thumbsDir)
	if err != nil {
		// If thumbnail generation fails, clean up original and return error
		defer func() {
			if err := os.Remove(originalPath); err != nil {
				fmt.Printf("[ERROR] Failed to remove original thumbnail: %v\n", err)
			}
		}()
		return "", nil, fmt.Errorf("failed to generate thumbnails: %w", err)
	}

	relativeOriginal := fmt.Sprintf("/media/images/og/%s", filename)
	relativeThumbnails := make([]string, len(thumbnailPaths))
	for i, thumbPath := range thumbnailPaths {
		relativeThumbnails[i] = fmt.Sprintf("/media/images/thumbs/%s", filepath.Base(thumbPath))
	}

	return relativeOriginal, relativeThumbnails, nil
}

// ProcessContentImageWithSizes handles content image processing with responsive sizes
// Creates responsive WebP versions for raster images or saves SVG as-is
// Returns main src path and srcSet string (srcSet is nil for SVGs)
func (p *ImageProcessor) ProcessContentImageWithSizes(data, fileID string) (string, *string, error) {
	if data == "" {
		return "", nil, fmt.Errorf("empty base64 data")
	}

	// The type, size and pixel checks; every refusal wraps ErrInvalidImage.
	mime, raw, err := ParseImageDataURL(data)
	if err != nil {
		return "", nil, err
	}
	ext := ExtensionForMIME(mime)

	// Get current month path for organization
	monthPath := getMonthPath()

	// Create month-based directory
	monthDir := filepath.Join(p.basePath, "images", monthPath)
	if err := os.MkdirAll(monthDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("failed to create month directory: %w", err)
	}

	// Handle SVG files (no resizing needed)
	if ext == "svg" {
		filename := fmt.Sprintf("%s.%s", fileID, ext)
		_, err := WriteImageFile(monthDir, filename, mime, raw)
		if err != nil {
			fmt.Printf("[ERROR] Failed to save SVG: %v\n", err)
			return "", nil, fmt.Errorf("failed to save SVG: %w", err)
		}

		relativePath := fmt.Sprintf("/media/images/%s/%s", monthPath, filename)
		return relativePath, nil, nil
	}

	// Handle raster images (PNG, JPG, WebP) - create responsive versions
	filename := fmt.Sprintf("%s.%s", fileID, ext)
	originalPath, err := WriteImageFile(monthDir, filename, mime, raw)
	if err != nil {
		fmt.Printf("[ERROR] Failed to save original image: %v\n", err)
		return "", nil, fmt.Errorf("failed to save original image: %w", err)
	}

	// Generate responsive WebP versions
	responsivePaths, err := p.generateContentImageSizes(originalPath, fileID, monthDir)
	if err != nil {
		// If responsive generation fails, clean up original and return error
		fmt.Printf("[ERROR] Responsive image generation failed, cleaning up original: %s\n", originalPath)
		defer func() {
			if err := os.Remove(originalPath); err != nil {
				fmt.Printf("[ERROR] Failed to remove original thumbnail: %v\n", err)
			}
		}()
		return "", nil, fmt.Errorf("failed to generate responsive images: %w", err)
	}

	// Build srcSet string and determine main src
	srcSet := p.buildContentImageSrcSet(responsivePaths, monthPath)
	mainSrc := fmt.Sprintf("/media/images/%s/%s_1920px.webp", monthPath, fileID)

	return mainSrc, &srcSet, nil
}

// generateContentImageSizes creates 1920px, 1080px, and 600px WebP versions
func (p *ImageProcessor) generateContentImageSizes(originalPath, fileID, monthDir string) ([]string, error) {
	// Open and decode the original image
	originalFile, err := os.Open(originalPath)
	if err != nil {
		fmt.Printf("[ERROR] Failed to open original file: %v\n", err)
		return nil, fmt.Errorf("failed to open original file: %w", err)
	}
	defer func() {
		if err := originalFile.Close(); err != nil {
			fmt.Printf("[ERROR] Failed to close original file: %v\n", err)
		}
	}()

	// Decode the image
	img, err := imaging.Decode(originalFile)
	if err != nil {
		fmt.Printf("[ERROR] Failed to decode image: %v\n", err)
		return nil, fmt.Errorf("failed to decode image: %w", err)
	}

	// Content image responsive sizes (different from OG thumbnail sizes)
	sizes := []int{1920, 1080, 600}
	responsivePaths := make([]string, len(sizes))

	for i, width := range sizes {
		// Resize image maintaining aspect ratio
		resized := imaging.Resize(img, width, 0, imaging.Lanczos)

		// Create WebP filename with content image naming pattern
		webpFilename := fmt.Sprintf("%s_%dpx.webp", fileID, width)
		webpPath := filepath.Join(monthDir, webpFilename)

		// Save as WebP using webp library
		err := webp.Save(webpPath, resized, &webp.Options{Quality: 85})
		if err != nil {
			// Clean up any previously created responsive images
			for j := range i {
				defer func() {
					if err := os.Remove(responsivePaths[j]); err != nil {
						fmt.Printf("[ERROR] Failed to remove responsive path thumbnail: %v\n", err)
					}
				}()
			}
			return nil, fmt.Errorf("failed to save WebP responsive image %s: %w", webpFilename, err)
		}

		responsivePaths[i] = webpPath
	}

	// Remove original image after successful WebP generation
	if err := os.Remove(originalPath); err != nil {
		fmt.Printf("[WARN] Failed to remove original image: %v\n", err)
	}

	return responsivePaths, nil
}

// buildContentImageSrcSet generates the srcSet string for responsive images
func (p *ImageProcessor) buildContentImageSrcSet(responsivePaths []string, monthPath string) string {
	sizes := []int{1920, 1080, 600}
	srcSetParts := make([]string, len(sizes))

	for i, width := range sizes {
		// Extract filename from full path
		filename := filepath.Base(responsivePaths[i])
		relativePath := fmt.Sprintf("/media/images/%s/%s", monthPath, filename)
		srcSetParts[i] = fmt.Sprintf("%s %dw", relativePath, width)
	}

	return strings.Join(srcSetParts, ", ")
}

// getMonthPath returns current month in YYYY-MM format for directory organization
func getMonthPath() string {
	now := time.Now()
	return now.Format("2006-01")
}

// ProcessResourceImageWithSizes handles resource image processing with responsive sizes.
// It creates responsive WebP versions for raster images and saves them to the 'resources' subdirectory.
// Returns main src path and srcSet string (srcSet is nil for SVGs).
func (p *ImageProcessor) ProcessResourceImageWithSizes(data, fileID string) (string, *string, error) {
	if data == "" {
		return "", nil, fmt.Errorf("empty base64 data")
	}

	// The type, size and pixel checks; every refusal wraps ErrInvalidImage.
	mime, raw, err := ParseImageDataURL(data)
	if err != nil {
		return "", nil, err
	}
	ext := ExtensionForMIME(mime)

	// Use a dedicated 'resources' path for organization
	const resourcePath = "resources"

	// Create resource-specific directory
	resourceDir := filepath.Join(p.basePath, "images", resourcePath)
	if err := os.MkdirAll(resourceDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("failed to create resources directory: %w", err)
	}

	// Handle SVG files (no resizing needed)
	if ext == "svg" {
		filename := fmt.Sprintf("%s.%s", fileID, ext)
		_, err := WriteImageFile(resourceDir, filename, mime, raw)
		if err != nil {
			fmt.Printf("[ERROR] Failed to save SVG for resource: %v\n", err)
			return "", nil, fmt.Errorf("failed to save SVG for resource: %w", err)
		}

		relativePath := fmt.Sprintf("/media/images/%s/%s", resourcePath, filename)
		return relativePath, nil, nil
	}

	// Handle raster images (PNG, JPG, WebP) - create responsive versions
	filename := fmt.Sprintf("%s.%s", fileID, ext)
	originalPath, err := WriteImageFile(resourceDir, filename, mime, raw)
	if err != nil {
		fmt.Printf("[ERROR] Failed to save original resource image: %v\n", err)
		return "", nil, fmt.Errorf("failed to save original resource image: %w", err)
	}

	// Generate responsive WebP versions
	responsivePaths, err := p.generateContentImageSizes(originalPath, fileID, resourceDir)
	if err != nil {
		// If responsive generation fails, clean up original and return error
		fmt.Printf("[ERROR] Responsive resource image generation failed, cleaning up original: %s\n", originalPath)
		defer func() {
			if err := os.Remove(originalPath); err != nil {
				fmt.Printf("[ERROR] Failed to remove original path: %v\n", err)
			}
		}()
		return "", nil, fmt.Errorf("failed to generate responsive resource images: %w", err)
	}

	// Build srcSet string and determine main src
	srcSet := p.buildContentImageSrcSet(responsivePaths, resourcePath)
	mainSrc := fmt.Sprintf("/media/images/%s/%s_1920px.webp", resourcePath, fileID)

	return mainSrc, &srcSet, nil
}

// ProcessURL downloads an image from an allowed https URL, checks it as an upload is
// checked, and generates responsive versions in the 'resources' directory. It returns
// the main src path and srcSet string. A URL, redirect or address the fetch refuses
// wraps ErrImageURLRefused; refused bytes wrap ErrInvalidImage.
func (p *ImageProcessor) ProcessURL(imageURL, fileID string, allowedHosts []string) (string, *string, error) {
	if imageURL == "" {
		return "", nil, fmt.Errorf("empty url provided")
	}

	// 1. Download the file
	raw, err := fetchImage(imageURL, allowedHosts)
	if err != nil {
		return "", nil, err
	}

	// 2. The type comes from the bytes; the same checks as an upload.
	mime, err := CheckDownloadedImage(raw)
	if err != nil {
		return "", nil, err
	}

	// 3. Prepare Target Directory (Resources)
	const resourcePath = "resources"
	resourceDir := filepath.Join(p.basePath, "images", resourcePath)
	if err := os.MkdirAll(resourceDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("failed to create resources directory: %w", err)
	}

	// 4. Save the download; generateContentImageSizes expects a file path
	filename := fmt.Sprintf("%s.%s", fileID, ExtensionForMIME(mime))
	downloadPath, err := WriteImageFile(resourceDir, filename, mime, raw)
	if err != nil {
		return "", nil, err
	}

	// 5. Generate Responsive Versions
	// This helper handles decoding, resizing (1920, 1080, 600), WebP conversion,
	// and clean-up of the 'downloadPath' original file.
	responsivePaths, err := p.generateContentImageSizes(downloadPath, fileID, resourceDir)
	if err != nil {
		// Cleanup on failure
		if removeErr := os.Remove(downloadPath); removeErr != nil {
			fmt.Printf("[ERROR] Failed to remove temp file after failure: %v\n", removeErr)
		}
		return "", nil, fmt.Errorf("failed to generate sizes: %w", err)
	}

	// 6. Build Return Values
	srcSet := p.buildContentImageSrcSet(responsivePaths, resourcePath)
	mainSrc := fmt.Sprintf("/media/images/%s/%s_1920px.webp", resourcePath, fileID)

	return mainSrc, &srcSet, nil
}
