package workspace

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

const (
	stepRole          = "role"
	stepDatabase      = "database"
	stepMigrations    = "migrations"
	stepSettings      = "settings"
	stepAdministrator = "administrator"
	stepOpen          = "open"

	// dropping is not a step of a creation; tests stop a deletion there.
	dropping = "drop"
)

var allSteps = []string{stepRole, stepDatabase, stepMigrations, stepSettings, stepAdministrator, stepOpen}

const (
	creating  = "creating"
	active    = "active"
	suspended = "suspended"
	deleting  = "deleting"
	deleted   = "deleted"
	released  = "released"
)

const (
	auditRequested     = "msp_workspace_requested"
	auditContinued     = "msp_workspace_continued"
	auditCreated       = "msp_workspace_created"
	auditFailed        = "msp_workspace_creation_failed"
	auditSuspended     = "msp_workspace_suspended"
	auditResumed       = "msp_workspace_resumed"
	auditDeleting      = "msp_workspace_deletion_confirmed"
	auditDeleted       = "msp_workspace_deleted"
	auditReleased      = "msp_workspace_address_released"
	auditFirstPassword = "msp_workspace_first_password_renewed"
)

const (
	createLimit = 15 * time.Minute
	dropLimit   = 2 * time.Minute
)

var (
	errBusy        = errors.New("another workspace is being created")
	errWrongState  = errors.New("the workspace is in another state")
	errAlreadyUsed = errors.New("somebody has signed in to the workspace already")
	errReload      = errors.New("the change is stored but not in force yet")
)

// service changes the list of workspaces. Main's database holds the list; ws is what this process serves.
type service struct {
	ws    *engine.Workspaces
	db    *database.DB
	audit *store.AuditLogsStore
	log   *slog.Logger

	mu      sync.Mutex
	running string

	// before and after run around a step; tests stop the work there, as a crash would.
	before, after func(step string) error
}

func (s *service) runningNow() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

func (s *service) claim(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running != "" {
		return false
	}
	s.running = id
	return true
}

func (s *service) release() {
	s.mu.Lock()
	s.running = ""
	s.mu.Unlock()
}

type newWorkspace struct {
	Name, Address, Username, Email, FirstName, LastName string
}

// create records the workspace and starts the work. The password it returns is stored only as a hash.
func (s *service) create(ctx context.Context, n newWorkspace, audit store.AuditEntry) (db.MspWorkspace, string, error) {
	id := uuid.NewString()
	if !s.claim(id) {
		return db.MspWorkspace{}, "", errBusy
	}
	started := false
	defer func() {
		if !started {
			s.release()
		}
	}()
	password, hash, err := s.newPassword(ctx)
	if err != nil {
		return db.MspWorkspace{}, "", err
	}
	enc, err := util.NewEncryption()
	if err != nil {
		return db.MspWorkspace{}, "", err
	}
	stored, err := enc.Encrypt(randomHex(24))
	if err != nil {
		return db.MspWorkspace{}, "", err
	}
	var by *string
	if audit.ActorUserID != "" {
		by = &audit.ActorUserID
	}
	row, err := s.db.Queries.InsertWorkspace(ctx, db.InsertWorkspaceParams{ID: id, Name: n.Name, Address: n.Address, DatabaseName: newDatabaseName(), PasswordEnc: &stored,
		AdminUsername: n.Username, AdminEmail: n.Email, AdminFirstName: n.FirstName, AdminLastName: n.LastName, AdminPasswordHash: &hash, CreatedByUserID: by})
	if err != nil {
		return db.MspWorkspace{}, "", err
	}
	s.record(ctx, audit, auditRequested, row, nil)
	started = true
	go s.run(row, audit)
	return row, password, nil
}

// resumeCreation continues where the last try stopped, with a new first password because nobody may have kept the old one.
func (s *service) resumeCreation(ctx context.Context, id string, audit store.AuditEntry) (db.MspWorkspace, string, error) {
	if !s.claim(id) {
		return db.MspWorkspace{}, "", errBusy
	}
	started := false
	defer func() {
		if !started {
			s.release()
		}
	}()
	password, hash, err := s.newPassword(ctx)
	if err != nil {
		return db.MspWorkspace{}, "", err
	}
	row, err := s.db.Queries.ResetWorkspaceAdministratorStep(ctx, db.ResetWorkspaceAdministratorStepParams{ID: id, AdminPasswordHash: &hash})
	if err != nil {
		return db.MspWorkspace{}, "", stateError(err)
	}
	s.record(ctx, audit, auditContinued, row, nil)
	started = true
	go s.run(row, audit)
	return row, password, nil
}

func (s *service) run(row db.MspWorkspace, audit store.AuditEntry) {
	ctx, cancel := context.WithTimeout(hostctx.WithMain(context.Background(), s.ws), createLimit)
	defer cancel()
	defer s.release()
	defer func() {
		if r := recover(); r != nil {
			s.stopped(ctx, row, audit, "", fmt.Errorf("panic: %v", r))
		}
	}()
	// The address must not open main any more once the row is there.
	if err := s.ws.Reload(ctx); err != nil {
		s.stopped(ctx, row, audit, "", err)
		return
	}
	for _, step := range allSteps {
		if slices.Contains(row.Done, step) {
			continue
		}
		next, err := s.step(ctx, row, step)
		if err != nil {
			s.stopped(ctx, row, audit, step, err)
			return
		}
		row = next
	}
	s.record(ctx, audit, auditCreated, row, nil)
}

func (s *service) step(ctx context.Context, row db.MspWorkspace, step string) (db.MspWorkspace, error) {
	if s.before != nil {
		if err := s.before(step); err != nil {
			return row, err
		}
	}
	if step == stepOpen {
		return s.open(ctx, row)
	}
	if err := s.do(ctx, row, step); err != nil {
		return row, err
	}
	if s.after != nil {
		if err := s.after(step); err != nil {
			return row, err
		}
	}
	next, err := s.db.Queries.FinishWorkspaceStep(ctx, db.FinishWorkspaceStepParams{ID: row.ID, Step: step})
	return next, stateError(err)
}

func (s *service) stopped(ctx context.Context, row db.MspWorkspace, audit store.AuditEntry, step string, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	s.log.Error("workspace not created", "workspace_id", row.ID, "address", row.Address, "step", step, "error", err)
	msg := stepProblem(step, err)
	if err := s.db.Queries.FailWorkspace(ctx, db.FailWorkspaceParams{ID: row.ID, LastError: &msg}); err != nil {
		s.log.Error("workspace: the reason was not stored", "workspace_id", row.ID, "error", err)
	}
	audit.Success = false
	s.record(ctx, audit, auditFailed, row, map[string]any{"step": step})
}

// do runs one step. Each can run again after it stopped anywhere in between.
func (s *service) do(ctx context.Context, row db.MspWorkspace, step string) error {
	c := cluster{s.db}
	enc, err := util.NewEncryption()
	if err != nil {
		return err
	}
	switch step {
	case stepRole:
		password, err := decrypted(enc, row.PasswordEnc)
		if err != nil {
			return err
		}
		return c.createRole(ctx, row.DatabaseName, password)
	case stepDatabase:
		return c.createDatabase(ctx, row.DatabaseName)
	}
	url, err := databaseURL(s.ws.Config().DatabaseURL, row.DatabaseName, row.PasswordEnc, enc)
	if err != nil {
		return err
	}
	if step == stepMigrations {
		return migrate.Run(url, s.log)
	}
	d, err := database.NewFromURL(ctx, url, 2, 0, s.ws.Config())
	if err != nil {
		return err
	}
	defer d.Close()
	switch step {
	case stepSettings:
		n, err := d.Queries.PrepareWorkspaceSettings(ctx, db.PrepareWorkspaceSettingsParams{ServerUrl: "https://" + row.Address, ServerHost: row.Address})
		if err == nil && n != 1 {
			err = fmt.Errorf("the new database has %d settings rows", n)
		}
		return err
	case stepAdministrator:
		return createAdministrator(ctx, d, row)
	}
	return fmt.Errorf("unknown step %q", step)
}

func createAdministrator(ctx context.Context, d *database.DB, row db.MspWorkspace) error {
	if row.AdminPasswordHash == nil {
		return errors.New("no first password")
	}
	u := &models.User{ID: uuid.NewString(), Username: row.AdminUsername, Email: row.AdminEmail, FirstName: &row.AdminFirstName, LastName: &row.AdminLastName,
		Role: "superadmin", IsActive: true, PasswordHash: row.AdminPasswordHash}
	err := store.NewUsersStore(d).CreateFirstAdmin(ctx, u, store.AuditEntry{Event: "setup_admin", Success: true, Metadata: map[string]any{"by": "workspace_creation"}})
	if err != nil && !errors.Is(err, store.ErrSetupCompleted) {
		return err
	}
	_, err = d.Queries.SetFirstAdministratorPassword(ctx, db.SetFirstAdministratorPasswordParams{Username: row.AdminUsername, PasswordHash: row.AdminPasswordHash})
	return err
}

func (s *service) open(ctx context.Context, row db.MspWorkspace) (db.MspWorkspace, error) {
	for _, step := range allSteps {
		if step != stepOpen && !slices.Contains(row.Done, step) {
			return row, fmt.Errorf("step %s is not done", step)
		}
	}
	return s.move(ctx, row.ID, active, creating)
}

// move stores the new state and puts it in force. When only the second part fails, the same call again repeats it.
func (s *service) move(ctx context.Context, id, to string, from ...string) (db.MspWorkspace, error) {
	row, err := s.db.Queries.MoveWorkspace(ctx, db.MoveWorkspaceParams{ID: id, ToState: to, FromStates: append(from, to)})
	if err != nil {
		return row, stateError(err)
	}
	if err := s.ws.Reload(ctx); err != nil {
		return row, fmt.Errorf("%w: %w", errReload, err)
	}
	return row, nil
}

// remove drops the database. A stop after the first change leaves "deleting", which is closed and can be repeated.
func (s *service) remove(ctx context.Context, row db.MspWorkspace, audit store.AuditEntry) (db.MspWorkspace, error) {
	if !s.claim(row.ID) {
		return row, errBusy
	}
	defer s.release()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dropLimit)
	defer cancel()
	if row.State == deleted || row.State == released {
		return s.move(ctx, row.ID, row.State)
	}
	row, err := s.move(ctx, row.ID, deleting, creating, suspended)
	if err != nil {
		return row, err
	}
	s.record(ctx, audit, auditDeleting, row, nil)
	if err := s.drop(ctx, row); err != nil {
		msg := "The database was not dropped. Delete the workspace again. " + shortReason(err)
		_ = s.db.Queries.FailWorkspace(ctx, db.FailWorkspaceParams{ID: row.ID, LastError: &msg})
		return row, err
	}
	// An address that was never open has no agents to keep away from main.
	to := deleted
	if !row.ActiveAt.Valid {
		to = released
	}
	row, err = s.move(ctx, row.ID, to, deleting)
	if err == nil || errors.Is(err, errReload) {
		s.record(ctx, audit, auditDeleted, row, nil)
	}
	return row, err
}

func (s *service) drop(ctx context.Context, row db.MspWorkspace) error {
	if s.before != nil {
		if err := s.before(dropping); err != nil {
			return err
		}
	}
	err := cluster{s.db}.drop(ctx, row.DatabaseName)
	if err == nil && s.after != nil {
		err = s.after(dropping)
	}
	return err
}

// renewFirstPassword works only until somebody has signed in.
func (s *service) renewFirstPassword(ctx context.Context, row db.MspWorkspace) (string, error) {
	password, hash, err := s.newPassword(ctx)
	if err != nil {
		return "", err
	}
	d, done, err := s.openDatabase(ctx, row)
	if err != nil {
		return "", err
	}
	defer done()
	id, err := d.Queries.RenewFirstAdministratorPassword(ctx, db.RenewFirstAdministratorPasswordParams{Username: row.AdminUsername, PasswordHash: &hash})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errAlreadyUsed
	}
	if err != nil {
		return "", err
	}
	if err := store.NewAuditLogsStore(d).Record(ctx, store.AuditEntry{Event: auditFirstPassword, TargetUserID: id, Success: true, Metadata: map[string]any{"by": "the server's administrator"}}); err != nil {
		s.log.Error("workspace: audit entry not written in the workspace", "workspace_id", row.ID, "error", err)
	}
	return password, d.Queries.RevokeAllSessionsForUser(ctx, id)
}

// openDatabase returns the pool the workspace is served from, held open until done is called.
func (s *service) openDatabase(ctx context.Context, row db.MspWorkspace) (d *database.DB, done func(), err error) {
	entry, err := s.ws.JobEntry(row.Address)
	if err != nil {
		return nil, nil, err
	}
	if entry == nil || entry.ID != row.ID {
		return nil, nil, engine.ErrWorkspaceNotServed
	}
	ctx, done = hostctx.LeasePools(ctx)
	d, err = s.ws.Pools().ForEntry(ctx, entry)
	if err == nil && d == nil {
		err = engine.ErrWorkspaceNotServed
	}
	if err != nil {
		done()
		return nil, nil, err
	}
	return d, done, nil
}

func (s *service) record(ctx context.Context, e store.AuditEntry, event string, row db.MspWorkspace, more map[string]any) {
	e.Event = event
	e.Metadata = map[string]any{"workspace_id": row.ID, "name": row.Name, "address": row.Address, "database": row.DatabaseName}
	for k, v := range more {
		e.Metadata[k] = v
	}
	if err := s.audit.Record(ctx, e); err != nil {
		s.log.Error("workspace: audit entry not written", "event", event, "workspace_id", row.ID, "error", err)
	}
}

func stateError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errWrongState
	}
	return err
}

func decrypted(enc *util.Encryption, v *string) (string, error) {
	if v != nil {
		if p := util.DecryptStored(enc, *v); p != "" {
			return p, nil
		}
	}
	return "", errors.New("the stored database password cannot be read")
}

func stepProblem(step string, err error) string {
	what := map[string]string{
		stepRole:          "The database user could not be created.",
		stepDatabase:      "The database could not be created.",
		stepMigrations:    "The tables could not be created.",
		stepSettings:      "The settings could not be stored.",
		stepAdministrator: "The administrator could not be created.",
		stepOpen:          "The workspace could not be opened.",
	}[step]
	if what == "" {
		what = "The creation stopped."
	}
	return what + " " + shortReason(err)
}

// shortReason never holds a statement or an address of the database server.
func shortReason(err error) string {
	var pgErr *pgconn.PgError
	var dirty gomigrate.ErrDirty
	switch {
	case errors.As(err, &pgErr):
		return "PostgreSQL answered: " + pgErr.Message + " (" + pgErr.Code + ")"
	case errors.As(err, &dirty):
		return "An earlier try was cut off in the middle of this. Delete the workspace and create it again."
	case errors.Is(err, context.DeadlineExceeded):
		return "It took too long."
	}
	return "The server log has the reason."
}

const passwordLength = 20

// passwordLength follows a longer rule of this server, up to what bcrypt can take.
func (s *service) passwordLength(ctx context.Context) int {
	settings, err := store.NewSettingsStore(s.db).GetFirst(ctx)
	if err != nil {
		return passwordLength
	}
	return min(max(passwordLength, config.ResolveConfig(ctx, s.ws.Config(), settings).PasswordMinLength), 72)
}

// newPassword returns a first password and what is stored of it.
func (s *service) newPassword(ctx context.Context) (password, hash string, err error) {
	if password, err = randomPassword(s.passwordLength(ctx)); err != nil {
		return "", "", err
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return password, string(h), err
}

// randomPassword has a character of every kind that a password rule can ask for, and none that is easy to misread.
func randomPassword(length int) (string, error) {
	kinds := []string{"ABCDEFGHJKLMNPQRSTUVWXYZ", "abcdefghijkmnpqrstuvwxyz", "23456789", "-+=.:"}
	for {
		b := make([]byte, length)
		for i := range b {
			all := strings.Join(kinds, "")
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(all))))
			if err != nil {
				return "", err
			}
			b[i] = all[n.Int64()]
		}
		if !slices.ContainsFunc(kinds, func(kind string) bool { return !strings.ContainsAny(string(b), kind) }) {
			return string(b), nil
		}
	}
}
