package services

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/utilities"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/webfetch"
	"github.com/AtRiskMedia/tractstack-go/pkg/config"
	"github.com/AtRiskMedia/tractstack-go/pkg/fonts"
)

// Reasons a font request is refused. Handlers answer each with a 400.
var (
	ErrFontUnknown = errors.New("there is no such font to choose")
	ErrFontFile    = errors.New("this is not a woff2 font file")
	ErrFontSize    = fmt.Errorf("a font file may be at most %d MB", MaxFontBytes>>20)
	ErrFontName    = errors.New("give the font a name of 60 characters or fewer: letters, digits, spaces and hyphens")
	ErrFontLimit   = errors.New("this site has as many added fonts as it can hold; remove one first")
	ErrFontInUse   = errors.New("this font is in use; choose another first")
	// ErrFontSource is an answer from the font library that could not be used.
	ErrFontSource = errors.New("the font library did not answer; try again in a moment")
)

const (
	// MaxFontBytes is the largest font file taken.
	MaxFontBytes     = 2 << 20
	maxAddedFonts    = 30
	fontCopyPrefix   = "core-"
	fontCatalogueTTL = 24 * time.Hour
	fontAPI          = "https://api.fontsource.org/v1/fonts"
	fontCDN          = "https://cdn.jsdelivr.net/npm/@fontsource/"
)

var (
	fontNameRegex = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} -]*$`)
	fontIDRegex   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	fontVersion   = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	fontRange     = regexp.MustCompile(`^U\+[0-9A-Fa-f?]+(-[0-9A-Fa-f]+)?(\s*,\s*U\+[0-9A-Fa-f?]+(-[0-9A-Fa-f]+)?)*$`)
	fontCopyInCSS = regexp.MustCompile(`core-[a-z0-9-]+\.woff2`)
	openLicences  = []string{"OFL-1.1", "Apache-2.0", "UFL-1.0", "MIT", "CC0-1.0", "Unlicense"}
	fontGenerics  = map[string]string{"serif": "serif", "monospace": "monospace", "handwriting": "cursive"}
)

// FontChoice is what an admin asks for: a pair of the core set, or a family for each part.
// Nothing at all is "what the site has now".
type FontChoice struct {
	Pair    string `json:"pair"`
	Heading string `json:"heading"`
	Text    string `json:"text"`
}

// FontOptions is what a site can choose from, and what it has.
type FontOptions struct {
	Chosen *types.BrandFonts `json:"chosen"`
	Core   fonts.Core        `json:"core"`
	// Added are the families this site found or uploaded. Their files are under /media/fonts.
	Added []fonts.Family `json:"added"`
	// CanAdd says whether this install lets a site add its own.
	CanAdd bool `json:"canAdd"`
}

// FoundFont is one result of a search.
type FoundFont struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Weights  []int  `json:"weights"`
}

type catalogueFont struct {
	ID       string   `json:"id"`
	Family   string   `json:"family"`
	Subsets  []string `json:"subsets"`
	Weights  []int    `json:"weights"`
	Styles   []string `json:"styles"`
	Category string   `json:"category"`
	License  string   `json:"license"`
}

// FontService is the one writer of a site's fonts: media/css/fonts.css, the files it names,
// and the BRAND_FONTS setting. It never touches custom.css.
type FontService struct {
	configService *ConfigService
	logger        *logging.ChanneledLogger
	web           *webfetch.Client
	api, cdn      string

	mu          sync.Mutex
	catalogue   []catalogueFont
	catalogueAt time.Time
}

// NewFontService creates the font service.
func NewFontService(configService *ConfigService, logger *logging.ChanneledLogger) *FontService {
	return &FontService{
		configService: configService, logger: logger, api: fontAPI, cdn: fontCDN,
		web: webfetch.New(20*time.Second, "api.fontsource.org", "cdn.jsdelivr.net"),
	}
}

func fontsCSSPath(tenantID string) string {
	return filepath.Join(tenant.MediaPath(tenantID), "css", "fonts.css")
}

func fontsDir(tenantID string) string {
	return filepath.Join(tenant.MediaPath(tenantID), "fonts")
}

func addedFontsPath(tenantID string) string {
	return filepath.Join(config.BackendPath, "config", tenantID, "fonts.json")
}

// Options lists what the site can choose from.
func (s *FontService) Options(tenantCtx *tenant.Context) (*FontOptions, error) {
	added, err := readAddedFonts(tenantCtx.TenantID)
	if err != nil {
		return nil, err
	}
	options := &FontOptions{Core: fonts.Set, Added: added, CanAdd: !config.EnableMultiTenant}
	if tenantCtx.Config != nil && tenantCtx.Config.BrandConfig != nil {
		options.Chosen = tenantCtx.Config.BrandConfig.BrandFonts
	}
	return options, nil
}

func readAddedFonts(tenantID string) ([]fonts.Family, error) {
	data, err := os.ReadFile(addedFontsPath(tenantID))
	if os.IsNotExist(err) {
		return []fonts.Family{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the added fonts: %w", err)
	}
	var added []fonts.Family
	if err := json.Unmarshal(data, &added); err != nil {
		return nil, fmt.Errorf("read the added fonts: %w", err)
	}
	return added, nil
}

func writeAddedFonts(tenantID string, added []fonts.Family) error {
	data, err := json.MarshalIndent(added, "", "  ")
	if err != nil {
		return err
	}
	return utilities.WriteFileAtomic(addedFontsPath(tenantID), data, 0o644)
}

func familyByID(id string, lists ...[]fonts.Family) *fonts.Family {
	for _, list := range lists {
		for i := range list {
			if list[i].ID == id {
				return &list[i]
			}
		}
	}
	return nil
}

// headingWeight is the weight a family's headings are drawn in: the one asked for, or its
// heaviest.
func headingWeight(family *fonts.Family, asked int) int {
	weight := 0
	for _, face := range family.Faces {
		if face.Weight == asked {
			return asked
		}
		weight = max(weight, face.Weight)
	}
	return weight
}

// Choose sets the site's fonts and returns what was stored; nil is "what the site has now".
func (s *FontService) Choose(tenantCtx *tenant.Context, choice FontChoice) (*types.BrandFonts, error) {
	tenantID := tenantCtx.TenantID
	lock := writeMutex(fontsCSSPath(tenantID))
	lock.Lock()
	defer lock.Unlock()

	var chosen *types.BrandFonts
	var css string
	copies := map[string][]byte{}
	if choice != (FontChoice{}) {
		added, err := readAddedFonts(tenantID)
		if err != nil {
			return nil, err
		}
		weight := 0
		if choice.Pair != "" {
			i := slices.IndexFunc(fonts.Set.Pairs, func(p fonts.Pair) bool { return p.ID == choice.Pair })
			if i < 0 {
				return nil, ErrFontUnknown
			}
			pair := fonts.Set.Pairs[i]
			choice.Heading, choice.Text, weight = pair.Heading, pair.Text, pair.HeadingWeight
		} else if config.EnableMultiTenant {
			return nil, ErrFontUnknown
		}
		heading := familyByID(choice.Heading, fonts.Set.Families, added)
		text := familyByID(choice.Text, fonts.Set.Families, added)
		if heading == nil || text == nil {
			return nil, ErrFontUnknown
		}
		if weight == 0 {
			// A core family on its own keeps the weight its pair gives it.
			for _, pair := range fonts.Set.Pairs {
				if pair.Heading == heading.ID {
					weight = pair.HeadingWeight
				}
			}
		}
		weight = headingWeight(heading, weight)
		chosen = &types.BrandFonts{
			Pair: choice.Pair, Heading: heading.ID, HeadingName: heading.Name, HeadingWeight: weight, Text: text.ID, TextName: text.Name,
		}
		css = fontsCSS(heading, weight, text, copies)
	}

	path := fontsCSSPath(tenantID)
	before, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("read fonts.css: %w", err)
	}
	for name, data := range copies {
		target := filepath.Join(fontsDir(tenantID), name)
		if _, err := os.Stat(target); err == nil {
			continue // the name holds its checksum
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, fmt.Errorf("create the fonts folder: %w", err)
		}
		if err := utilities.WriteFileAtomic(target, data, 0o644); err != nil {
			return nil, fmt.Errorf("write a font: %w", err)
		}
	}

	put := func(content []byte) error {
		if len(content) == 0 {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return utilities.WriteFileAtomic(path, content, 0o644)
	}
	if _, err := s.configService.UpdateBrand(tenantCtx, func(cfg *tenant.Config) error {
		if cfg.BrandConfig == nil {
			return errors.New("brand configuration not loaded")
		}
		if err := put([]byte(css)); err != nil {
			return fmt.Errorf("write fonts.css: %w", err)
		}
		cfg.BrandConfig.BrandFonts = chosen
		cfg.BrandConfig.StylesVer = max(time.Now().Unix(), cfg.BrandConfig.StylesVer+1)
		return nil
	}); err != nil {
		if undo := put(before); undo != nil {
			s.logger.System().Error("fonts.css was not put back", "tenantId", tenantID, "error", undo)
		}
		return nil, err
	}
	// Pages already open still name the files of the choice before this one.
	s.removeOldCopies(tenantID, css+string(before))
	return chosen, nil
}

// removeOldCopies deletes the copies of core fonts that none of the given CSS names. Only
// files this service copied have the prefix, so Inter's three and added fonts stay.
func (s *FontService) removeOldCopies(tenantID, css string) {
	named := map[string]bool{}
	for _, name := range fontCopyInCSS.FindAllString(css, -1) {
		named[name] = true
	}
	entries, err := os.ReadDir(fontsDir(tenantID))
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), fontCopyPrefix) && !named[entry.Name()] {
			if err := os.Remove(filepath.Join(fontsDir(tenantID), entry.Name())); err != nil {
				s.logger.System().Warn("An unused font was not removed", "tenantId", tenantID, "file", entry.Name(), "error", err)
			}
		}
	}
}

func nearestWeight(weights []int, wanted int) int {
	return slices.MinFunc(weights, func(a, b int) int { return max(a-wanted, wanted-a) - max(b-wanted, wanted-b) })
}

// fontsCSS is the whole of fonts.css, with the core files it names added to copies. A
// character a font lacks is drawn in the site's own fonts, which custom.css declares.
func fontsCSS(heading *fonts.Family, weight int, text *fonts.Family, copies map[string][]byte) string {
	var css strings.Builder
	css.WriteString("/* Written by Branding > Fonts. Changes made here are lost at the next choice. */\n")
	face := func(name string, face fonts.Face, weights string) {
		file := face.File
		if data, ok := fonts.Read(face.File); ok {
			file = fontCopyPrefix + strings.TrimSuffix(face.File, ".woff2") + "-" + face.SHA256[:10] + ".woff2"
			copies[file] = data
		}
		fmt.Fprintf(&css, "@font-face {\n  font-family: '%s';\n  src: url('../fonts/%s') format('woff2');\n  font-weight: %s;\n  font-display: swap;\n", name, file, weights)
		if face.Range != "" {
			fmt.Fprintf(&css, "  unicode-range: %s;\n", face.Range)
		}
		css.WriteString("}\n")
	}
	// One weight serves for all of a heading's, so it is never thickened by the browser.
	for _, f := range heading.Faces {
		if f.Weight == weight {
			face("Site-Heading", f, "1 1000")
		}
	}
	// Text has a regular and a bold, whatever weights the family calls them.
	var weights []int
	for _, f := range text.Faces {
		weights = append(weights, f.Weight)
	}
	regular, bold := nearestWeight(weights, 400), nearestWeight(weights, 700)
	for _, f := range text.Faces {
		switch {
		case regular == bold:
			face("Site-Text", f, "1 1000")
		case f.Weight == regular:
			face("Site-Text", f, "400")
		case f.Weight == bold:
			face("Site-Text", f, "700")
		}
	}
	fmt.Fprintf(&css, ".site-fonts {\n  --font-main: 'Site-Text', 'Font-Main';\n  --font-action: 'Site-Heading', 'Font-Action';\n  font-family: 'Site-Text', 'Font-Main', %s;\n}\n", text.Generic)
	// The editor draws its own marks inside a pane; they stay in its own font.
	css.WriteString(".site-fonts .compositor-chrome {\n  --font-main: 'Font-Main';\n  --font-action: 'Font-Action';\n  font-family: 'Font-Main', sans-serif;\n}\n")
	return css.String()
}

// Upload adds a font file of the admin's own.
func (s *FontService) Upload(tenantCtx *tenant.Context, name string, data []byte) (*fonts.Family, error) {
	name = strings.Join(strings.Fields(name), " ")
	if len([]rune(name)) > 60 || !fontNameRegex.MatchString(name) {
		return nil, ErrFontName
	}
	if err := checkFontFile(data); err != nil {
		return nil, err
	}
	family := fonts.Family{ID: "own-" + strings.ToLower(security.GenerateULID()), Name: name, Generic: "sans-serif"}
	return s.add(tenantCtx.TenantID, family, []fonts.Face{{Weight: 400}}, [][]byte{data})
}

// checkFontFile takes only a woff2 file whose header gives the length it has.
func checkFontFile(data []byte) error {
	if len(data) > MaxFontBytes {
		return ErrFontSize
	}
	if len(data) < 48 || string(data[:4]) != "wOF2" || int(binary.BigEndian.Uint32(data[8:12])) != len(data) {
		return ErrFontFile
	}
	return nil
}

// add writes a family's files under names of the server's own and lists it.
func (s *FontService) add(tenantID string, family fonts.Family, faces []fonts.Face, data [][]byte) (*fonts.Family, error) {
	lock := writeMutex(fontsCSSPath(tenantID))
	lock.Lock()
	defer lock.Unlock()
	added, err := readAddedFonts(tenantID)
	if err != nil {
		return nil, err
	}
	if have := familyByID(family.ID, added); have != nil {
		return have, nil
	}
	if len(added) >= maxAddedFonts {
		return nil, ErrFontLimit
	}
	if err := os.MkdirAll(fontsDir(tenantID), 0o755); err != nil {
		return nil, fmt.Errorf("create the fonts folder: %w", err)
	}
	for i, face := range faces {
		sum := sha256.Sum256(data[i])
		face.SHA256 = hex.EncodeToString(sum[:])
		face.File = "added-" + face.SHA256[:24] + ".woff2"
		if err := utilities.WriteFileAtomic(filepath.Join(fontsDir(tenantID), face.File), data[i], 0o644); err != nil {
			return nil, fmt.Errorf("write a font: %w", err)
		}
		family.Faces = append(family.Faces, face)
	}
	if err := writeAddedFonts(tenantID, append(added, family)); err != nil {
		return nil, fmt.Errorf("list the font: %w", err)
	}
	return &family, nil
}

// Remove takes an added family off the site, unless it is the one in use.
func (s *FontService) Remove(tenantCtx *tenant.Context, id string) error {
	lock := writeMutex(fontsCSSPath(tenantCtx.TenantID))
	lock.Lock()
	defer lock.Unlock()
	if chosen := tenantCtx.Config.BrandConfig.BrandFonts; chosen != nil && (chosen.Heading == id || chosen.Text == id) {
		return ErrFontInUse
	}
	added, err := readAddedFonts(tenantCtx.TenantID)
	if err != nil {
		return err
	}
	family := familyByID(id, added)
	if family == nil {
		return ErrFontUnknown
	}
	files := family.Faces
	rest := slices.DeleteFunc(slices.Clone(added), func(f fonts.Family) bool { return f.ID == id })
	if err := writeAddedFonts(tenantCtx.TenantID, rest); err != nil {
		return err
	}
	for _, face := range files {
		shared := slices.ContainsFunc(rest, func(f fonts.Family) bool {
			return slices.ContainsFunc(f.Faces, func(other fonts.Face) bool { return other.File == face.File })
		})
		if !shared {
			_ = os.Remove(filepath.Join(fontsDir(tenantCtx.TenantID), filepath.Base(face.File)))
		}
	}
	return nil
}

// Find searches the open font library by name.
func (s *FontService) Find(ctx context.Context, query string) ([]FoundFont, error) {
	catalogue, err := s.library(ctx)
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	starts, holds := []FoundFont{}, []FoundFont{}
	for _, font := range catalogue {
		name := strings.ToLower(font.Family)
		if query == "" || !strings.Contains(name, query) {
			continue
		}
		found := FoundFont{ID: font.ID, Name: font.Family, Category: font.Category, Weights: font.Weights}
		if strings.HasPrefix(name, query) {
			starts = append(starts, found)
		} else {
			holds = append(holds, found)
		}
	}
	found := append(starts, holds...)
	return found[:min(len(found), 24)], nil
}

// library is the open font library's list, kept for a day.
func (s *FontService) library(ctx context.Context) ([]catalogueFont, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.catalogue != nil && time.Since(s.catalogueAt) < fontCatalogueTTL {
		return s.catalogue, nil
	}
	page, err := s.web.Get(ctx, s.api, 8<<20)
	if err == nil {
		var all []catalogueFont
		if err = json.Unmarshal(page.Body, &all); err == nil {
			s.catalogue = slices.DeleteFunc(all, func(f catalogueFont) bool {
				return !slices.Contains(openLicences, f.License) || !slices.Contains(f.Subsets, "latin") ||
					!slices.Contains(f.Styles, "normal") || len(f.Weights) == 0 || !fontIDRegex.MatchString(f.ID) ||
					!fontNameRegex.MatchString(f.Family)
			})
			s.catalogueAt = time.Now()
			return s.catalogue, nil
		}
	}
	s.logger.System().Warn("The font library could not be read", "error", err)
	if s.catalogue != nil {
		return s.catalogue, nil
	}
	return nil, ErrFontSource
}

var fontFaceBlock = regexp.MustCompile(`@font-face\s*{[^}]*}`)
var fontFaceRange = regexp.MustCompile(`unicode-range:\s*([^;}]+)`)

// Install adds a family from the open font library: its regular and its bold, or the
// nearest it has, for Latin letters.
func (s *FontService) Install(ctx context.Context, tenantCtx *tenant.Context, id string) (*fonts.Family, error) {
	catalogue, err := s.library(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(catalogue, func(f catalogueFont) bool { return f.ID == id })
	if i < 0 {
		return nil, ErrFontUnknown
	}
	font := catalogue[i]
	fail := func(err error) (*fonts.Family, error) {
		s.logger.System().Warn("A font could not be fetched", "font", id, "error", err)
		return nil, ErrFontSource
	}

	page, err := s.web.Get(ctx, s.cdn+id+"/package.json", 256<<10)
	if err != nil {
		return fail(err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(page.Body, &pkg); err != nil || !fontVersion.MatchString(pkg.Version) {
		return fail(fmt.Errorf("version %q: %v", pkg.Version, err))
	}
	base := s.cdn + id + "@" + pkg.Version + "/"

	weights := []int{nearestWeight(font.Weights, 400)}
	if bold := nearestWeight(font.Weights, 700); bold != weights[0] {
		weights = append(weights, bold)
	}
	var faces []fonts.Face
	var data [][]byte
	for _, weight := range weights {
		css, err := s.web.Get(ctx, fmt.Sprintf("%s%d.css", base, weight), 1<<20)
		if err != nil {
			return fail(err)
		}
		for _, subset := range []string{"latin", "latin-ext"} {
			if !slices.Contains(font.Subsets, subset) {
				continue
			}
			name := fmt.Sprintf("%s-%s-%d-normal.woff2", id, subset, weight)
			face := fonts.Face{Weight: weight}
			for _, block := range fontFaceBlock.FindAllString(string(css.Body), -1) {
				if found := fontFaceRange.FindStringSubmatch(block); found != nil && strings.Contains(block, "/"+name) {
					if r := strings.TrimSpace(found[1]); fontRange.MatchString(r) {
						face.Range = r
					}
				}
			}
			file, err := s.web.Get(ctx, base+"files/"+name, MaxFontBytes)
			if err != nil {
				return fail(err)
			}
			if err := checkFontFile(file.Body); err != nil {
				return fail(err)
			}
			faces, data = append(faces, face), append(data, file.Body)
		}
	}
	generic := fontGenerics[font.Category]
	if generic == "" {
		generic = "sans-serif"
	}
	return s.add(tenantCtx.TenantID, fonts.Family{ID: "lib-" + id, Name: font.Family, Generic: generic}, faces, data)
}

// PairCSS declares a pair of the core set as Site-Heading and Site-Text, with the files at
// base. A first draft is shown in it before anything on the site is changed.
func PairCSS(id, base string) string {
	i := slices.IndexFunc(fonts.Set.Pairs, func(pair fonts.Pair) bool { return pair.ID == id })
	if i < 0 {
		return ""
	}
	pair := fonts.Set.Pairs[i]
	copies := map[string][]byte{}
	css := fontsCSS(familyByID(pair.Heading, fonts.Set.Families), pair.HeadingWeight, familyByID(pair.Text, fonts.Set.Families), copies)
	return coreCopy.ReplaceAllString(css, "url('"+base+"$1.woff2')")
}

// coreCopy is the name a core file has in a site's folder: its own, with its hash.
var coreCopy = regexp.MustCompile(`url\('\.\./fonts/` + fontCopyPrefix + `([a-z0-9-]+)-[0-9a-f]{10}\.woff2'\)`)
