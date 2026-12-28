package app

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Recurring checklists: ticks made through checklist links are cleared every
// day, week or month (a daily routine, a weekly shopping list). Ticks live
// outside the encrypted text, so the server can reset them without reading
// anything. Boxes ticked inside the text itself (by editing) stay.
var recurringReset = feature{
	name: "recurring-reset",
	meta: func(c hookCtx, m *metaResp) { m.Reset, m.ResetAt = c.cfg.Reset, c.cfg.ResetAt },
	every: func(ctx context.Context, d *db.DB, now time.Time) error {
		notes, err := d.NotesWithConfig("reset_at")
		if err != nil {
			return err
		}
		for _, n := range notes {
			if n.Frozen {
				continue
			}
			if err := resetTicks(d, n.ID, now); err != nil {
				return err
			}
		}
		return nil
	},
}

func resetTicks(d *db.DB, id int64, now time.Time) error {
	current, unlock, err := d.LockConfig(id)
	defer unlock()
	if errors.Is(err, db.ErrNotFound) { // deleted a moment ago
		return nil
	}
	if err != nil {
		return err
	}
	cfg := parseConfig(current)
	if cfg.Reset == "" || cfg.ResetAt == 0 || cfg.ResetAt > now.Unix() {
		return nil
	}
	if err := d.ResetChecks(id); err != nil {
		return err
	}
	cfg.ResetAt = nextReset(cfg.Reset, time.Unix(cfg.ResetAt, 0))
	for cfg.ResetAt <= now.Unix() { // the server was down for a while
		cfg.ResetAt = nextReset(cfg.Reset, time.Unix(cfg.ResetAt, 0))
	}
	if err := d.SetConfig(id, cfg.String()); err != nil {
		return err
	}
	log.Printf("reset checklist of note %d", id)
	return nil
}

func nextReset(every string, from time.Time) int64 {
	switch every {
	case "weekly":
		return from.AddDate(0, 0, 7).Unix()
	case "monthly":
		return from.AddDate(0, 1, 0).Unix()
	}
	return from.AddDate(0, 0, 1).Unix()
}
