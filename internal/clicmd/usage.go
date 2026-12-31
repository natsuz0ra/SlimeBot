package clicmd

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/repositories"
	"slimebot/internal/services/usage"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func (c *invocation) usage() error {
	q := domain.UsageQuery{GroupBy: cmp.Or(c.flag("--by"), "model")}
	if !slices.Contains([]string{"model", "project", "session"}, q.GroupBy) {
		return invalid("invalid usage grouping")
	}
	period := cmp.Or(c.flag("--period"), "today")
	if period != "all" {
		days, ok := map[string]int{"today": 1, "7d": 7, "30d": 30}[period]
		if !ok {
			return invalid("invalid usage period")
		}
		now := time.Now()
		start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).AddDate(0, 0, 1-days)
		q.Since = &start
	}
	items := []domain.UsageSummary{}
	path, err := filepath.Abs(c.cfg.DBPath)
	if err != nil {
		return err
	}
	if _, err = os.Stat(path); err == nil {
		// Do not invoke NewSQLite here: opening a live host's DB must never run
		// migrations or recover its pending checkpoints.
		uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
		if !strings.HasPrefix(uri.Path, "/") {
			uri.Path = "/" + uri.Path
		}
		db, err := gorm.Open(sqlite.Open(uri.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			return err
		}
		repo := repositories.New(db)
		defer repo.Close()
		if db.Migrator().HasTable(&domain.UsageRecord{}) {
			items, err = usage.NewService(repo).Summary(c.ctx, q)
			if err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if c.has("--json") {
		return c.output(items)
	}
	table := tabwriter.NewWriter(c.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "GROUP\tREQUESTS\tINPUT\tOUTPUT\tTOTAL\tCACHE HIT")
	for _, item := range items {
		rate := float64(item.CacheReadInputTokens) * 100 / float64(max(1, item.TotalInputTokens))
		fmt.Fprintf(table, "%s\t%d\t%d\t%d\t%d\t%.1f%%\n", cmp.Or(item.GroupKey, "(none)"), item.RequestCount, item.TotalInputTokens, item.OutputTokens, item.TotalTokens, rate)
	}
	return table.Flush()
}
