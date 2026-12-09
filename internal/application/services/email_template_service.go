// Package services provides business logic and orchestration for the application.
package services

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"strings"
	texttemplate "text/template"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/caching/types"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/email/templates"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"golang.org/x/net/html"
)

// EmailTemplate represents the root schema of the parallel email builder.
// The Blocks array uses json.RawMessage to defer polymorphic type evaluation
// until the template is explicitly compiled by the execution engine.
type EmailTemplate struct {
	Subject string            `json:"subject"`
	Blocks  []json.RawMessage `json:"blocks"`
}

// EmailTemplateService manages the storage, retrieval, and compilation of isolated email JSON schemas.
type EmailTemplateService struct {
	loader tenant.EmailConfigLoader
	logger *logging.ChanneledLogger
}

// NewEmailTemplateService creates a new instance of the email template service.
func NewEmailTemplateService(loader tenant.EmailConfigLoader, logger *logging.ChanneledLogger) *EmailTemplateService {
	return &EmailTemplateService{
		loader: loader,
		logger: logger,
	}
}

// GetTemplate fetches the requested template, strictly enforcing the fallback hierarchy.
// If a tenant corrupts or deletes their local override, the system automatically
// degrades to the physical codebase template to guarantee transactional delivery.
func (s *EmailTemplateService) GetTemplate(tenantID, category, templateName string) (*EmailTemplate, error) {

	filename := fmt.Sprintf("%s.json", templateName)

	data, err := s.loader.ReadTemplate(tenantID, category, filename)
	if err != nil {
		return nil, fmt.Errorf("failed to read template data: %w", err)
	}

	var tmpl EmailTemplate
	if err := json.Unmarshal(data, &tmpl); err != nil {
		return nil, fmt.Errorf("failed to parse template JSON: %w", err)
	}

	return &tmpl, nil
}

// SaveTemplate persists an EmailTemplate to the tenant's specific configuration directory,
// functioning as an override to the codebase fallback.
func (s *EmailTemplateService) SaveTemplate(tenantID, category, templateName string, template *EmailTemplate) error {

	data, err := json.MarshalIndent(template, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal template: %w", err)
	}

	filename := fmt.Sprintf("%s.json", templateName)
	if err := s.loader.WriteTemplate(tenantID, category, filename, data); err != nil {
		return fmt.Errorf("failed to write template file: %w", err)
	}

	return nil
}

// ListTemplates returns merged system + tenant email manifests (administrative titles and names).
func (s *EmailTemplateService) ListTemplates(tenantID string) (map[string][]tenant.EmailTemplateListEntry, error) {

	templates, err := s.loader.ListTemplates(tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to list templates via loader: %w", err)
	}

	return templates, nil
}

// ErrEmailImageVariable marks a template in which an image depends on a variable.
var ErrEmailImageVariable = errors.New("an image in an email cannot use a variable")

// Compile renders the EmailTemplate into its final subject and HTML body strings.
// This serves as the single source of truth for rendering logic used by both
// the background worker and the real-time previewer. siteBase is the tenant's link
// base (TenantSiteBase); with an empty base, scheme-less links are dropped. A template
// whose images depend on a variable is refused (CheckImages).
func (s *EmailTemplateService) Compile(tmpl *EmailTemplate, data map[string]any, brand *types.BrandConfig, siteBase string) (string, string, error) {
	siteURL := strings.TrimSpace(siteBase)
	footerText := ""
	if brand != nil {
		footerText = strings.TrimSpace(brand.Slogan)
	}

	// 1. Compile Subject (text/template)
	subjectTmpl, err := texttemplate.New("subject").Option("missingkey=error").Parse(tmpl.Subject)
	if err != nil {
		return "", "", fmt.Errorf("failed to parse subject template string: %w", err)
	}

	var subjectBuf bytes.Buffer
	if err := subjectTmpl.Execute(&subjectBuf, data); err != nil {
		return "", "", fmt.Errorf("failed to execute subject template: %w", err)
	}
	compiledSubject := subjectBuf.String()

	if err := s.CheckImages(tmpl, data, siteURL); err != nil {
		return "", "", fmt.Errorf("failed to compile email: %w", err)
	}
	compiledBody, err := compileEmailBody(tmpl, data, siteURL)
	if err != nil {
		return "", "", err
	}

	// 4. Wrap inside the standard TractStack HTML layout
	finalHTML := templates.GetEmailLayout(templates.EmailLayoutProps{
		Content:    compiledBody,
		FooterText: footerText,
	})

	return compiledSubject, finalHTML, nil
}

// compileEmailBody renders the blocks to HTML and then injects the variables.
func compileEmailBody(tmpl *EmailTemplate, data map[string]any, siteURL string) (string, error) {
	// 2. Compile Polymorphic JSON Blocks to Base HTML
	rawHTML, err := ParseEmailBlocks(tmpl.Blocks, siteURL, data)
	if err != nil {
		return "", fmt.Errorf("failed to parse JSON blocks to HTML: %w", err)
	}

	// 3. Inject variables securely using context-aware html/template escaping
	bodyTmpl, err := template.New("body").Option("missingkey=default").Parse(rawHTML)
	if err != nil {
		return "", fmt.Errorf("failed to parse html template string: %w", err)
	}

	var bodyBuf bytes.Buffer
	if err := bodyTmpl.Execute(&bodyBuf, data); err != nil {
		return "", fmt.Errorf("failed to execute html template: %w", err)
	}
	return bodyBuf.String(), nil
}

// emailVariableName finds the names a template reads, as in {{.ResetURL}}.
var emailVariableName = regexp.MustCompile(`\.([A-Za-z_][A-Za-z0-9_]*)`)

// CheckImages returns ErrEmailImageVariable when an image of the rendered email depends
// on a variable: a mail client fetches an image as soon as the email is opened, so an
// image address carrying a value (a password reset link, say) would hand that value to
// the image's server without a click. The body is rendered twice, once with every text
// value replaced by a marker and once with it empty, and the image tags of the two
// results must be the same. The values replaced are those in data and every name the
// template reads, so a template is judged the same way when it is saved (no data) and
// when it is sent.
func (s *EmailTemplateService) CheckImages(tmpl *EmailTemplate, data map[string]any, siteBase string) error {
	siteURL := strings.TrimSpace(siteBase)
	names := map[string]bool{}
	for _, block := range tmpl.Blocks {
		for _, match := range emailVariableName.FindAllSubmatch(block, -1) {
			names[string(match[1])] = true
		}
	}
	marked := replaceTextValues(data, "zqvaluezq")
	blank := replaceTextValues(data, "")
	for name := range names {
		if _, known := data[name]; !known {
			marked[name] = "zqvaluezq"
			blank[name] = ""
		}
	}
	withValues, err := compileEmailBody(tmpl, marked, siteURL)
	if err != nil {
		return err
	}
	withoutValues, err := compileEmailBody(tmpl, blank, siteURL)
	if err != nil {
		return err
	}
	if !slices.Equal(imageTags(withValues), imageTags(withoutValues)) {
		return ErrEmailImageVariable
	}
	return nil
}

// replaceTextValues returns a copy of data with every string value, at any depth of
// nested maps, replaced by text.
func replaceTextValues(data map[string]any, text string) map[string]any {
	out := make(map[string]any, len(data))
	for key, value := range data {
		switch typed := value.(type) {
		case string:
			out[key] = text
		case map[string]any:
			out[key] = replaceTextValues(typed, text)
		default:
			out[key] = value
		}
	}
	return out
}

// imageTags lists every img tag of an HTML fragment, as written.
func imageTags(fragment string) []string {
	var tags []string
	tokenizer := html.NewTokenizer(strings.NewReader(fragment))
	for {
		kind := tokenizer.Next()
		if kind == html.ErrorToken {
			return tags
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		raw := string(tokenizer.Raw())
		if name, _ := tokenizer.TagName(); string(name) == "img" {
			tags = append(tags, raw)
		}
	}
}
