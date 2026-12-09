package services

import (
	"fmt"
	"net/mail"
	"strings"
	"time"

	domainUser "github.com/AtRiskMedia/tractstack-go/internal/domain/user"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/tenant"
	"golang.org/x/crypto/bcrypt"
)

// AdminAccountService manages Storykeep staff accounts (not the caller's own password).
type AdminAccountService struct {
	logger      *logging.ChanneledLogger
	authService *AuthService
}

// NewAdminAccountService creates an AdminAccountService.
func NewAdminAccountService(logger *logging.ChanneledLogger, authService *AuthService) *AdminAccountService {
	return &AdminAccountService{logger: logger, authService: authService}
}

// CreateAdminInput is the create payload.
type CreateAdminInput struct {
	Username           string
	Email              string
	DisplayName        string
	Role               string
	Password           string
	MustChangePassword bool
}

// UpdateAdminInput is the update payload (nil pointers = leave unchanged).
type UpdateAdminInput struct {
	Username    *string
	Email       *string
	DisplayName *string
	Role        *string
	Password    *string
}

// normaliseAccountEmail trims and lower-cases an account's email and requires one bare
// address, like name@example.com.
func normaliseAccountEmail(email string) (string, error) {
	e := strings.ToLower(strings.TrimSpace(email))
	parsed, err := mail.ParseAddress(e)
	if err != nil || parsed.Address != e {
		return "", fmt.Errorf("invalid email address")
	}
	return e, nil
}

func (s *AdminAccountService) logAuth(msg string, args ...any) {
	if s.logger != nil {
		s.logger.Auth().Info(msg, args...)
	}
}

func (s *AdminAccountService) List(p *AdminPrincipal, tenantCtx *tenant.Context) ([]*domainUser.Admin, error) {
	if p == nil || p.Role != "admin" {
		return nil, fmt.Errorf("forbidden")
	}
	return tenantCtx.AdminRepo().List()
}

func (s *AdminAccountService) Create(p *AdminPrincipal, in CreateAdminInput, tenantCtx *tenant.Context) (*domainUser.Admin, error) {
	if p == nil || p.Role != "admin" {
		return nil, fmt.Errorf("forbidden")
	}
	role := strings.TrimSpace(in.Role)
	if role != "admin" && role != "editor" {
		return nil, fmt.Errorf("invalid role")
	}
	if role == "admin" && !p.IsMain {
		return nil, fmt.Errorf("only the main admin can create admin accounts")
	}
	username := strings.TrimSpace(in.Username)
	if username == "" {
		return nil, fmt.Errorf("username is required")
	}
	if reservedAdminUsername(username) {
		return nil, fmt.Errorf("username is reserved")
	}
	if len(in.Password) < minPasswordLength {
		return nil, fmt.Errorf("password must be at least %d characters", minPasswordLength)
	}
	if strings.TrimSpace(in.Email) == "" {
		return nil, fmt.Errorf("email is required")
	}
	email, err := normaliseAccountEmail(in.Email)
	if err != nil {
		return nil, err
	}

	repo := tenantCtx.AdminRepo()
	if existing, _ := repo.FindByUsername(username); existing != nil {
		return nil, fmt.Errorf("username already exists")
	}
	if existing, _ := repo.FindByEmail(email); existing != nil {
		return nil, fmt.Errorf("email already exists")
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	createdBy := p.Sub
	admin := &domainUser.Admin{
		ID:                 security.GenerateULID(),
		Username:           username,
		Email:              email,
		DisplayName:        strings.TrimSpace(in.DisplayName),
		Role:               role,
		IsMain:             false,
		PasswordHash:       string(hashed),
		MustChangePassword: in.MustChangePassword,
		TokenVersion:       0,
		CreatedBy:          &createdBy,
		CreatedAt:          time.Now().UTC(),
	}
	if err := repo.Store(admin); err != nil {
		return nil, err
	}
	s.logAuth("Admin account created", "actor", p.Sub, "newId", admin.ID, "role", role, "tenantId", tenantCtx.TenantID)
	return admin, nil
}

func (s *AdminAccountService) Update(p *AdminPrincipal, id string, in UpdateAdminInput, tenantCtx *tenant.Context) (*domainUser.Admin, error) {
	if p == nil || p.Role != "admin" {
		return nil, fmt.Errorf("forbidden")
	}
	repo := tenantCtx.AdminRepo()
	target, err := repo.FindByID(id)
	if err != nil || target == nil {
		return nil, fmt.Errorf("account not found")
	}
	if target.IsMain {
		return nil, fmt.Errorf("cannot edit main admin via this endpoint")
	}
	if target.Role == "admin" && !p.IsMain {
		return nil, fmt.Errorf("only the main admin can edit admin accounts")
	}
	if p.Sub == target.ID {
		return nil, fmt.Errorf("use account self-service for your own profile")
	}

	if in.Username != nil {
		u := strings.TrimSpace(*in.Username)
		if reservedAdminUsername(u) {
			return nil, fmt.Errorf("username is reserved")
		}
		if other, _ := repo.FindByUsername(u); other != nil && other.ID != target.ID {
			return nil, fmt.Errorf("username already exists")
		}
		target.Username = u
	}
	// The account is signed out (its token version moves) only when its email, role or
	// password really changes: the edit form sends every field on each save.
	if in.Email != nil {
		e, err := normaliseAccountEmail(*in.Email)
		if err != nil {
			return nil, err
		}
		if e != strings.ToLower(target.Email) {
			if other, _ := repo.FindByEmail(e); other != nil && other.ID != target.ID {
				return nil, fmt.Errorf("email already exists")
			}
			target.Email = e
			target.TokenVersion++
		}
	}
	if in.DisplayName != nil {
		target.DisplayName = strings.TrimSpace(*in.DisplayName)
	}
	if in.Role != nil {
		r := strings.TrimSpace(*in.Role)
		if r != "admin" && r != "editor" {
			return nil, fmt.Errorf("invalid role")
		}
		if r != target.Role {
			if !p.IsMain {
				return nil, fmt.Errorf("only the main admin can change roles")
			}
			target.Role = r
			target.TokenVersion++
		}
	}
	if in.Password != nil && *in.Password != "" {
		if len(*in.Password) < minPasswordLength {
			return nil, fmt.Errorf("password must be at least %d characters", minPasswordLength)
		}
		hashed, err := bcrypt.GenerateFromPassword([]byte(*in.Password), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		target.PasswordHash = string(hashed)
		target.TokenVersion++
	}

	if err := repo.Update(target); err != nil {
		return nil, err
	}
	if s.authService != nil {
		s.authService.InvalidateAdminPrincipalCache(tenantCtx, target.ID)
	}
	s.logAuth("Admin account updated", "actor", p.Sub, "targetId", target.ID, "tenantId", tenantCtx.TenantID)
	return target, nil
}

func (s *AdminAccountService) Delete(p *AdminPrincipal, id string, tenantCtx *tenant.Context) error {
	if p == nil || p.Role != "admin" {
		return fmt.Errorf("forbidden")
	}
	repo := tenantCtx.AdminRepo()
	target, err := repo.FindByID(id)
	if err != nil || target == nil {
		return fmt.Errorf("account not found")
	}
	if target.IsMain {
		return fmt.Errorf("cannot delete main admin")
	}
	if p.Sub == target.ID {
		return fmt.Errorf("cannot delete yourself via this endpoint")
	}
	if target.Role == "admin" && !p.IsMain {
		return fmt.Errorf("only the main admin can delete admin accounts")
	}
	if err := repo.Delete(id); err != nil {
		return err
	}
	if s.authService != nil {
		s.authService.InvalidateAdminPrincipalCache(tenantCtx, id)
	}
	s.logAuth("Admin account deleted", "actor", p.Sub, "targetId", id, "tenantId", tenantCtx.TenantID)
	return nil
}

// UpdateMe updates the caller's own display name and email. Every call needs the
// caller's current password. A changed email must be one bare address no other account
// uses, and it moves the token version, so emailChanged tells the caller to issue a new
// session; an unchanged email changes nothing about the session.
func (s *AdminAccountService) UpdateMe(p *AdminPrincipal, displayName, email *string, currentPassword string, tenantCtx *tenant.Context) (admin *domainUser.Admin, emailChanged bool, err error) {
	if p == nil || p.Sub == "" {
		return nil, false, fmt.Errorf("forbidden")
	}
	repo := tenantCtx.AdminRepo()
	admin, err = repo.FindByID(p.Sub)
	if err != nil || admin == nil {
		return nil, false, fmt.Errorf("account not found")
	}
	if currentPassword == "" {
		return nil, false, fmt.Errorf("current password is required")
	}
	if !ownPasswordMatches(admin, currentPassword, tenantCtx) {
		return nil, false, fmt.Errorf("current password is incorrect")
	}
	if displayName != nil {
		admin.DisplayName = strings.TrimSpace(*displayName)
	}
	if email != nil {
		e, err := normaliseAccountEmail(*email)
		if err != nil {
			return nil, false, err
		}
		if e != strings.ToLower(admin.Email) {
			if other, _ := repo.FindByEmail(e); other != nil && other.ID != admin.ID {
				return nil, false, fmt.Errorf("email already exists")
			}
			admin.Email = e
			admin.TokenVersion++
			emailChanged = true
		}
	}
	if err := repo.Update(admin); err != nil {
		return nil, false, err
	}
	if s.authService != nil {
		s.authService.InvalidateAdminPrincipalCache(tenantCtx, admin.ID)
	}
	return admin, emailChanged, nil
}

// DeleteSelf allows non-main users to delete their own account.
func (s *AdminAccountService) DeleteSelf(p *AdminPrincipal, tenantCtx *tenant.Context) error {
	if p == nil || p.IsMain || p.Sub == "" {
		return fmt.Errorf("forbidden")
	}
	if err := tenantCtx.AdminRepo().Delete(p.Sub); err != nil {
		return err
	}
	if s.authService != nil {
		s.authService.InvalidateAdminPrincipalCache(tenantCtx, p.Sub)
	}
	s.logAuth("Admin self-deleted", "actor", p.Sub, "tenantId", tenantCtx.TenantID)
	return nil
}
