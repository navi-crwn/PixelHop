package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// AccountState keeps apart who set an account's status: this PixelHop (its control center) or the hub.
// users.status is what counts everywhere else, the stricter of the two. The two times are those of the last
// hub messages applied, in Unix milliseconds, so an older message that arrives late changes nothing.
type AccountState struct {
	Local, Hub string // active, locked or suspended
	StatusAt   int64  // the last account.status (or sign-in ticket)
	ProfileAt  int64  // the last profile.updated
}

var strictness = map[string]int{"active": 0, "locked": 1, "suspended": 2}

// Effective is the stricter of the two.
func (s AccountState) Effective() string {
	if strictness[s.Hub] > strictness[s.Local] {
		return s.Hub
	}
	return s.Local
}

// AccountState reads who set u's status. An account with no record, or whose status was changed by a version
// that did not keep one, gets it worked out from the audit trail: a status the hub is not known to have set
// counts as set here, so no hub message lifts it.
func (d *DB) AccountState(ctx context.Context, u *User) (AccountState, error) {
	s := AccountState{Local: "active", Hub: "active"}
	err := d.QueryRowContext(ctx, `SELECT local_status,hub_status,status_at,profile_at FROM account_state WHERE user_id=?`, u.ID).
		Scan(&s.Local, &s.Hub, &s.StatusAt, &s.ProfileAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, err
	}
	if s.Effective() == u.Status {
		return s, nil
	}
	s.Local, s.Hub = "active", "active"
	if u.Status == "active" {
		return s, nil
	}
	fromHub, err := d.statusFromHub(ctx, u)
	if fromHub {
		s.Hub = u.Status
	} else {
		s.Local = u.Status
	}
	return s, err
}

// statusFromHub looks for the entry that brought the account into its present status.
func (d *DB) statusFromHub(ctx context.Context, u *User) (fromHub bool, err error) {
	if !u.HelinkID.Valid {
		return false, nil
	}
	rows, err := d.QueryContext(ctx, `SELECT action,detail FROM hop_audit WHERE target=? AND action IN
		('user.suspend','user.lock','user.activate','event.account.status','event.profile.updated','profile.updated')
		ORDER BY id DESC LIMIT 500`, u.HelinkID.String)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var action, raw string
		if err := rows.Scan(&action, &raw); err != nil {
			return false, err
		}
		var detail struct{ Status string }
		json.Unmarshal([]byte(raw), &detail)
		status, hub := detail.Status, true
		switch action {
		case "user.suspend":
			status, hub = "suspended", false
		case "user.lock":
			status, hub = "locked", false
		case "user.activate":
			status, hub = "active", false
		}
		if status != u.Status {
			break // before this the account was in another status
		}
		fromHub = hub // the oldest entry with the present status is the one that set it
	}
	return fromHub, rows.Err()
}

func (d *DB) SaveAccountState(ctx context.Context, userID int64, s AccountState) error {
	_, err := d.ExecContext(ctx, `INSERT INTO account_state (user_id,local_status,hub_status,status_at,profile_at) VALUES (?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET local_status=excluded.local_status, hub_status=excluded.hub_status,
		status_at=excluded.status_at, profile_at=excluded.profile_at`, userID, s.Local, s.Hub, s.StatusAt, s.ProfileAt)
	return err
}

// MovedEmail ends the stand-in address of an account that lost its own. It can never receive mail (RFC 2606).
const MovedEmail = "@moved.invalid"

// ReleaseEmail takes an address off an account that no longer has it at the hub (or at Google), so the person who has
// it now can use it. Nothing else about the account changes: it stays with its own HOP ID or Google account, which gives
// it its present address at the next sign-in or profile message.
func (d *DB) ReleaseEmail(ctx context.Context, u *User) error {
	_, err := d.ExecContext(ctx, `UPDATE users SET email='hop-id-' || id || ? WHERE id=? AND (helink_id IS NOT NULL OR google_id IS NOT NULL)`, MovedEmail, u.ID)
	return err
}
