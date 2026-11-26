// Package m02 is M02: multi-tenant IAM. AD-02(a): row-level tenant_id,
// always taken from the auth context (validated session), never from
// request parameters. Frozen numbers: login lockout 5 failures / 15 min.
package m02

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"system-base/internal/audit"
	"system-base/internal/authctx"
	"system-base/internal/contract"
	"system-base/internal/kernel"
	"system-base/internal/security"
)

const (
	MaxLoginFailures = 5
	LockDuration     = 15 * time.Minute
)

// ErrInvalidCredentials is the ONE message for unknown user AND wrong
// password — they must be indistinguishable.
var ErrInvalidCredentials = errors.New("invalid username or password")

var ErrLocked = errors.New("account locked")

type Tenant struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
}

type Org struct {
	ID        string `json:"id"`
	TenantID  string `json:"tenant_id"`
	ParentID  string `json:"parent_id"`
	Name      string `json:"name"`
	Ancestors string `json:"ancestors"` // e.g. "/root/eng/"
}

type User struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	DeptID       string          `json:"dept_id"`
	Username     string          `json:"username"`
	PasswordHash string          `json:"-"`
	Salt         string          `json:"-"`
	Disabled     bool            `json:"disabled"`
	Permissions  map[string]bool `json:"-"`
	Scope        authctx.Scope   `json:"-"`
}

// Record is a generic tenant-owned data row used to prove tenant filtering.
type Record struct {
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
	OwnerID  string `json:"owner_id"`
	DeptID   string `json:"dept_id"`
	Value    string `json:"value"`
}

type session struct {
	Token    string
	UserID   string
	TenantID string
	DeptID   string
	Scope    authctx.Scope
}

type Service struct {
	mu        sync.Mutex
	tenants   map[string]*Tenant
	orgs      map[string]*Org
	users     map[string]*User
	byName    map[string]string // username -> userID
	sessions  map[string]*session
	records   map[string]*Record
	attempts  map[string]int
	lockedTil map[string]time.Time
	actions   map[string]bool // registered permission actions
	Audit     audit.Store
	Now       func() time.Time
}

func New(a audit.Store) *Service {
	return &Service{
		tenants: map[string]*Tenant{}, orgs: map[string]*Org{},
		users: map[string]*User{}, byName: map[string]string{},
		sessions: map[string]*session{}, records: map[string]*Record{},
		attempts: map[string]int{}, lockedTil: map[string]time.Time{},
		actions: map[string]bool{}, Audit: a, Now: time.Now,
	}
}

// --- tenants ---

func (s *Service) CreateTenant(id, name string) *Tenant {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &Tenant{ID: id, Name: name}
	s.tenants[id] = t
	return t
}

// DisableTenant disables the tenant and immediately invalidates ALL its sessions.
func (s *Service) DisableTenant(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tenants[id]; ok {
		t.Disabled = true
	}
	for tok, sess := range s.sessions {
		if sess.TenantID == id {
			delete(s.sessions, tok)
		}
	}
}

// --- orgs ---

func (s *Service) CreateOrg(o Org) *Org {
	s.mu.Lock()
	defer s.mu.Unlock()
	anc := "/"
	if p, ok := s.orgs[o.ParentID]; ok {
		anc = p.Ancestors + p.ID + "/"
	}
	o.Ancestors = anc
	cp := o
	s.orgs[o.ID] = &cp
	return &cp
}

var ErrOrgNotEmpty = errors.New("org has children or members, delete forbidden")

func (s *Service) DeleteOrg(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.orgs {
		if o.ParentID == id {
			return ErrOrgNotEmpty
		}
	}
	for _, u := range s.users {
		if u.DeptID == id {
			return ErrOrgNotEmpty
		}
	}
	delete(s.orgs, id)
	return nil
}

func (s *Service) Org(id string) (*Org, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.orgs[id]
	return o, ok
}

// --- users & auth ---

func (s *Service) CreateUser(u User, password string) *User {
	s.mu.Lock()
	defer s.mu.Unlock()
	hash, salt := security.HashPassword(password)
	u.PasswordHash, u.Salt = hash, salt
	if u.Permissions == nil {
		u.Permissions = map[string]bool{}
	}
	if u.Scope == "" {
		u.Scope = authctx.ScopeSelf
	}
	cp := u
	s.users[u.ID] = &cp
	s.byName[u.Username] = u.ID
	return &cp
}

func (s *Service) Login(username, password string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	if til, ok := s.lockedTil[username]; ok && now.Before(til) {
		return "", ErrLocked
	}
	uid, ok := s.byName[username]
	var u *User
	if ok {
		u = s.users[uid]
	}
	// Unknown user and wrong password: identical error, both count as failures.
	if !ok || u == nil || u.Disabled || !security.VerifyPassword(password, u.Salt, u.PasswordHash) {
		s.attempts[username]++
		if s.attempts[username] >= MaxLoginFailures {
			s.lockedTil[username] = now.Add(LockDuration)
			s.attempts[username] = 0
		}
		return "", ErrInvalidCredentials
	}
	if t, ok := s.tenants[u.TenantID]; ok && t.Disabled {
		return "", ErrInvalidCredentials
	}
	s.attempts[username] = 0
	tok := security.NewToken()
	s.sessions[tok] = &session{Token: tok, UserID: u.ID, TenantID: u.TenantID, DeptID: u.DeptID, Scope: u.Scope}
	return tok, nil
}

// Authenticate resolves a token to an auth context. Tenant comes from here only.
func (s *Service) Authenticate(token string) (authctx.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[token]
	if !ok {
		return authctx.Context{}, false
	}
	return authctx.Context{UserID: sess.UserID, TenantID: sess.TenantID, DeptID: sess.DeptID, Scope: sess.Scope, Token: token}, true
}

func (s *Service) SessionCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// ChangePassword changes the password and invalidates ALL existing sessions of the user.
func (s *Service) ChangePassword(userID, newPassword string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[userID]
	if !ok {
		return fmt.Errorf("user not found")
	}
	hash, salt := security.HashPassword(newPassword)
	u.PasswordHash, u.Salt = hash, salt
	for tok, sess := range s.sessions {
		if sess.UserID == userID {
			delete(s.sessions, tok)
		}
	}
	return nil
}

func (s *Service) DisableUser(userID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.users[userID]; ok {
		u.Disabled = true
	}
	for tok, sess := range s.sessions {
		if sess.UserID == userID {
			delete(s.sessions, tok)
		}
	}
}

// --- RBAC ---

func (s *Service) RegisterAction(action string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.actions[action] = true
}

// Authorize: an UNREGISTERED action is denied by default for everyone,
// including admins, and the denial writes exactly 1 audit record.
func (s *Service) Authorize(ac authctx.Context, action, ip string) bool {
	s.mu.Lock()
	registered := s.actions[action]
	u := s.users[ac.UserID]
	granted := registered && u != nil && u.Permissions[action]
	s.mu.Unlock()
	if !granted {
		s.Audit.Append(audit.Record{
			Actor: ac.UserID, TenantID: ac.TenantID, Action: "authz.denied",
			Target: action, IP: ip, At: s.Now(),
			After: map[string]any{"registered": registered},
		})
		return false
	}
	return true
}

func (s *Service) Grant(userID, action string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u, ok := s.users[userID]; ok {
		u.Permissions[action] = true
	}
}

// --- tenant-filtered data (repository layer) ---

func (s *Service) PutRecord(r Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := r
	s.records[r.ID] = &cp
}

// GetRecord enforces tenant filtering from the auth context: a record of
// another tenant is indistinguishable from a missing record.
func (s *Service) GetRecord(ac authctx.Context, id string) (*Record, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	if !ok || r.TenantID != ac.TenantID {
		return nil, false
	}
	return r, true
}

// ListRecords applies data-scope filtering inside the tenant.
func (s *Service) ListRecords(ac authctx.Context) []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	for _, r := range s.records {
		if r.TenantID != ac.TenantID {
			continue
		}
		switch ac.Scope {
		case authctx.ScopeAll:
			out = append(out, *r)
		case authctx.ScopeSelf:
			if r.OwnerID == ac.UserID {
				out = append(out, *r)
			}
		case authctx.ScopeDept:
			if r.DeptID == ac.DeptID {
				out = append(out, *r)
			}
		case authctx.ScopeDeptBelow:
			if r.DeptID == ac.DeptID {
				out = append(out, *r)
				continue
			}
			if org, ok := s.orgs[r.DeptID]; ok {
				if userOrg, ok2 := s.orgs[ac.DeptID]; ok2 && strings.HasPrefix(org.Ancestors, userOrg.Ancestors+userOrg.ID+"/") {
					out = append(out, *r)
				}
			}
		}
	}
	return out
}

// --- plugin wrapper ---

type Plugin struct{ Svc *Service }

func (p *Plugin) Manifest() kernel.Manifest {
	return kernel.Manifest{
		ID: "m02-iam", Version: "1.0.0", KernelRange: ">=1.0.0",
		Permissions: []string{"iam.user.read", "iam.user.write"},
	}
}
func (p *Plugin) Init(context.Context) error      { return nil }
func (p *Plugin) Start(context.Context) error     { return nil }
func (p *Plugin) Stop(context.Context) error      { return nil }
func (p *Plugin) Uninstall(context.Context) error { return nil }

func (p *Plugin) Routes() []kernel.Route {
	return []kernel.Route{
		{Method: "POST", Pattern: "/api/auth/login", Handler: p.login},
		{Method: "GET", Pattern: "/api/iam/records/{id}", Handler: p.getRecord},
	}
}

func (p *Plugin) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password string }
	if err := decodeJSON(r, &body); err != nil {
		contract.WriteError(w, r, http.StatusBadRequest, &contract.AppError{Code: 1006})
		return
	}
	tok, err := p.Svc.Login(body.Username, body.Password)
	if err != nil {
		if errors.Is(err, ErrLocked) {
			contract.WriteError(w, r, http.StatusTooManyRequests, &contract.AppError{Code: 1004})
			return
		}
		contract.WriteError(w, r, http.StatusUnauthorized, &contract.AppError{Code: 1001})
		return
	}
	contract.WriteOK(w, map[string]any{"token": tok})
}

func (p *Plugin) getRecord(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	ac, ok := p.Svc.Authenticate(tok)
	if !ok {
		contract.WriteError(w, r, http.StatusUnauthorized, &contract.AppError{Code: 1001})
		return
	}
	// NOTE: any tenant_id in query params is deliberately ignored (AD-02).
	rec, found := p.Svc.GetRecord(ac, kernel.PathValue(r, "id"))
	if !found {
		contract.WriteError(w, r, http.StatusNotFound, &contract.AppError{Code: 1003, Target: kernel.PathValue(r, "id")})
		return
	}
	contract.WriteOK(w, rec)
}

func decodeJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	return jsonDecode(r, v)
}
