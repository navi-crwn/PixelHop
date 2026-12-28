// Command pixelhop runs the PixelHop image host.
//
//	pixelhop                      start the server (same as "serve")
//	pixelhop user add EMAIL [--admin]
//	pixelhop user passwd EMAIL
//	pixelhop user admin EMAIL
//	pixelhop user merge OLD_EMAIL NEW_EMAIL
//	pixelhop import --images images.json [--mysql DSN]
//	pixelhop version
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/navi-crwn/pixelhop/internal/app"
	"github.com/navi-crwn/pixelhop/internal/config"
	"github.com/navi-crwn/pixelhop/internal/db"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "pixelhop:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if cmd == "version" || cmd == "--version" || cmd == "-v" {
		fmt.Println("pixelhop", app.Version)
		return nil
	}
	if cmd == "help" || cmd == "--help" || cmd == "-h" {
		fmt.Print(usage)
		return nil
	}
	// Client commands talk to a server and need no local data folder.
	switch cmd {
	case "push":
		return pushCmd(args)
	case "login":
		return loginCmd(args)
	}

	switch cmd { // a mistyped command must not create the data folder and database first
	case "serve", "user", "import", "clean-media":
	default:
		fmt.Print(usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return err
	}
	open := db.Open
	if cmd == "user" && len(args) > 1 && args[0] == "merge" && slices.Contains(args, "--dry-run") || cmd == "clean-media" && slices.Contains(args, "--dry-run") {
		open = db.OpenReadOnly // a dry run writes nothing, not even a pending migration
	} else if err := canWrite(cfg.DataDir); err != nil {
		return err
	}
	d, err := open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer d.Close()

	switch cmd {
	case "serve":
		log := slog.New(slog.NewTextHandler(os.Stdout, nil))
		a, err := app.New(cfg, d, log)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return a.Run(ctx)
	case "user":
		return userCmd(cfg, d, args)
	case "import":
		return importCmd(cfg, d, args)
	case "clean-media":
		return cleanCmd(cfg, d, args)
	}
	return fmt.Errorf("unknown command %q", cmd)
}

// canWrite says plainly what is wrong when the data folder belongs to somebody else, as a folder mounted into a
// container easily does. SQLite only says "unable to open database file".
func canWrite(dir string) error {
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return fmt.Errorf("PixelHop runs as user %d and cannot write to its data folder %s; give the folder to that user: %w", os.Getuid(), dir, err)
	}
	f.Close()
	return os.Remove(f.Name())
}

const usage = `PixelHop — image hosting in one small binary.

Usage:
  pixelhop [serve]                     start the web server
  pixelhop user add EMAIL [--admin]    create an account (asks for a password)
  pixelhop user passwd EMAIL           set a new password
  pixelhop user admin EMAIL            make an account an admin
  pixelhop user merge OLD NEW [--dry-run]
                                       move everything of OLD (images, albums, keys, webhooks,
                                       photo) into NEW, then close OLD; --dry-run only prints numbers
  pixelhop import --images FILE [--mysql DSN]
                                       bring over images (and users) from PixelHop 2
  pixelhop clean-media [--dry-run]     take hidden data out of pictures and videos an older version
                                       stored: a second picture behind the first with its own location,
                                       for example. The server can keep running, and you can stop it and
                                       go on later; --dry-run only counts
  pixelhop version

On your own computer, with an account on a PixelHop server:
  pixelhop login --key KEY [--server URL]
                                       save the address of the server and your API key
  pixelhop push FILE...                upload files and print their links (-h lists the options)

Settings come from environment variables; see .env.example.
`

func userCmd(cfg *config.Config, d *db.DB, args []string) error {
	if len(args) < 2 {
		return errors.New("usage: pixelhop user add|passwd|admin EMAIL")
	}
	ctx := context.Background()
	sub, email := args[0], strings.TrimSpace(args[1])
	switch sub {
	case "add":
		pw, err := askPassword()
		if err != nil {
			return err
		}
		u := &db.User{Email: email, PassHash: app.HashPassword(pw), QuotaBytes: cfg.DefaultQuota}
		if len(args) > 2 && args[2] == "--admin" {
			u.Role = "admin"
		}
		if err := d.InsertUser(ctx, u); err != nil {
			return err
		}
		fmt.Printf("Created %s (%s)\n", email, u.Role)
	case "merge":
		// pixelhop user merge OLD_EMAIL NEW_EMAIL [--dry-run]
		var rest []string
		dry := false
		for _, x := range args[2:] {
			if x == "--dry-run" {
				dry = true
			} else {
				rest = append(rest, x)
			}
		}
		if len(rest) != 1 {
			return errors.New("usage: pixelhop user merge OLD_EMAIL NEW_EMAIL [--dry-run]")
		}
		from, err := d.UserByEmail(ctx, email)
		if err != nil {
			return fmt.Errorf("no account with email %s", email)
		}
		into, err := d.UserByEmail(ctx, strings.TrimSpace(rest[0]))
		if err != nil {
			return fmt.Errorf("no account with email %s (sign in once first)", rest[0])
		}
		if from.ID == into.ID {
			return errors.New("that is the same account")
		}
		if from.HelinkID.Valid {
			return fmt.Errorf("%s is linked to a HOP ID of its own; nothing was moved", email)
		}
		plan := d.PlanMerge(ctx, from, into)
		verb := "Moved"
		if dry {
			verb = "Would move"
		} else if plan, err = d.MergeUsers(ctx, from.ID, into.ID); err != nil {
			return err
		}
		fmt.Printf("%s from %s into %s:\n", verb, email, into.Email)
		fmt.Printf("  images %d (%s), albums %d, API keys %d, webhooks %d, hidden reminder cards %d\n",
			plan.Images, humanSize(plan.StorageBytes), plan.Albums, plan.APIKeys, plan.Webhooks, plan.Reminders)
		fmt.Printf("  profile photo: %s; content warning moves: %v\n", orNone(plan.Avatar), plan.Warning)
		fmt.Printf("  storage of %s after: %s; quota %s -> %s\n", into.Email, humanSize(plan.UsedAfter), humanSize(plan.QuotaBefore), humanSize(plan.QuotaAfter))
		if plan.APIKeys > 0 || plan.Webhooks > 0 {
			fmt.Printf("  WARNING: %d API key(s) and %d webhook(s) of the old account move too and will reach ALL pictures of %s. Check first that both accounts belong to the same person.\n", plan.APIKeys, plan.Webhooks, into.Email)
		}
		if plan.OldIsAdmin {
			fmt.Printf("  Note: the old account is an admin. The admin role is NOT moved (HOP ID decides roles).\n")
		}
		if dry {
			fmt.Println("Nothing was changed (--dry-run). Run again without it to do it.")
		} else {
			fmt.Printf("The old account %s is closed: its password, Google link and sessions are gone.\n", email)
		}
	case "passwd", "admin":
		u, err := d.UserByEmail(ctx, email)
		if err != nil {
			return fmt.Errorf("no account with email %s", email)
		}
		if sub == "admin" {
			u.Role = "admin"
		} else {
			pw, err := askPassword()
			if err != nil {
				return err
			}
			u.PassHash = app.HashPassword(pw)
			d.DeleteUserSessions(ctx, u.ID)
		}
		if err := d.UpdateUser(ctx, u); err != nil {
			return err
		}
		fmt.Println("Done.")
	default:
		return fmt.Errorf("unknown user command %q", sub)
	}
	return nil
}

func cleanCmd(cfg *config.Config, d *db.DB, args []string) error {
	dry := false
	for _, x := range args {
		if x != "--dry-run" {
			return errors.New("usage: pixelhop clean-media [--dry-run]")
		}
		dry = true
	}
	// Files written by root could not be deleted by the server afterwards.
	if st, err := os.Stat(cfg.DataDir); err == nil && !dry {
		if own, ok := st.Sys().(*syscall.Stat_t); ok && int(own.Uid) != os.Getuid() {
			return fmt.Errorf("the data folder %s belongs to user %d; run this as that user: sudo -u '#%d' ...", cfg.DataDir, own.Uid, own.Uid)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	r, err := app.CleanMedia(ctx, cfg, d, dry, func(r app.CleanReport) {
		fmt.Printf("  %d files (%s), %d with hidden data\n", r.Looked, humanSize(r.Read), r.Cleaned)
	})
	fmt.Printf("Pictures and videos looked at: %d (%s)\nWith hidden data: %d\n", r.Looked, humanSize(r.Read), r.Cleaned)
	for _, k := range []string{"gps", "camera", "extra"} {
		if n := r.Kinds[k]; n > 0 {
			fmt.Printf("  %s: %d\n", map[string]string{"gps": "location", "camera": "camera details", "extra": "a second picture or clip"}[k], n)
		}
	}
	if len(r.Failed) > 0 {
		fmt.Printf("Left alone, because the file is missing or can't be read: %s\n", strings.Join(r.Failed, " "))
	}
	switch {
	case errors.Is(err, context.Canceled):
		fmt.Println("Stopped. Run it again to go on from here.")
		return nil
	case err != nil:
		return fmt.Errorf("%w (what is done stays done; run it again to go on)", err)
	case dry:
		fmt.Printf("Nothing was changed (--dry-run). Cleaning them would free %s.\n", humanSize(r.Saved))
	default:
		fmt.Printf("Done. %s less in storage. Copies of the old files in your backups stay until those are rotated.\n", humanSize(r.Saved))
	}
	return nil
}

func askPassword() (string, error) {
	if pw := os.Getenv("PIXELHOP_PASSWORD"); pw != "" {
		return pw, nil
	}
	fmt.Print("Password (8+ characters): ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	pw := strings.TrimRight(line, "\r\n")
	if err != nil && pw == "" {
		return "", err
	}
	if len(pw) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	return pw, nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n>>10)
}
