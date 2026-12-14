package backup

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// retain keeps only the newest daily dump (and archive tarball). Full dumps now
// carry the intraday minute_bars hypertable (~270 MB/day and growing with TDX
// imports), so older copies cost real disk for little value. Recovery only ever
// needs "the last good state"; longer history lives in the Parquet archive.
const retain = 1

func Dir() string {
	d := os.Getenv("BACKUP_DIR")
	if d == "" {
		return "backups"
	}
	return d
}

func dumpBin() string {
	b := os.Getenv("PGDUMP_BIN")
	if b == "" {
		return "pg_dump"
	}
	return b
}

func Start(dsn string) {
	go func() {
		runOnce(dsn)
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			runOnce(dsn)
		}
	}()
}

func runOnce(dsn string) {
	if err := Run(dsn, time.Now()); err != nil {
		log.Printf("backup: %v", err)
	}
}

// archiveDir is where the datasource service writes cold daily_bars archives.
// They are part of the backup set: an archived year lives only there.
func archiveDir() string {
	if d := os.Getenv("ARCHIVE_DIR"); d != "" {
		return d
	}
	return "/archive"
}

// backupArchives tars the Parquet archive directory next to the database dump.
// A missing or empty directory is not an error: fresh installs have no archive
// yet, and the dump is still the important half.
func backupArchives(dir string, now time.Time) error {
	src := archiveDir()
	info, err := os.Stat(src)
	if err != nil || !info.IsDir() {
		return nil
	}
	// Only worth a tarball when there is at least one archive file; an empty
	// directory (or just a placeholder) means nothing has been archived yet.
	hasArchive := false
	_ = filepath.WalkDir(src, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr == nil && !entry.IsDir() && strings.HasSuffix(entry.Name(), ".parquet") {
			hasArchive = true
			return filepath.SkipAll
		}
		return nil
	})
	if !hasArchive {
		return nil
	}
	day := now.Format("2006-01-02")
	out := filepath.Join(dir, "archive-"+day+".tar.gz")
	if _, err := os.Stat(out); err == nil {
		return nil
	}
	cmd := exec.Command("tar", "-czf", out, "-C", filepath.Dir(src), filepath.Base(src))
	cmd.Env = os.Environ()
	if output, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(out)
		return fmt.Errorf("tar %s: %w: %s", src, err, strings.TrimSpace(string(output)))
	}
	log.Printf("backup: wrote %s", out)
	return pruneArchives(dir)
}

func pruneArchives(dir string) error {
	matches, err := filepath.Glob(filepath.Join(dir, "archive-*.tar.gz"))
	if err != nil {
		return err
	}
	sort.Strings(matches)
	if len(matches) <= retain {
		return nil
	}
	for _, p := range matches[:len(matches)-retain] {
		if err := os.Remove(p); err != nil {
			log.Printf("backup: remove %s: %v", p, err)
			continue
		}
		log.Printf("backup: pruned %s", p)
	}
	return nil
}

func Run(dsn string, now time.Time) error {
	dir := Dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	day := now.Format("2006-01-02")
	out := filepath.Join(dir, "record-"+day+".sql")
	if _, err := os.Stat(out); err == nil {
		// The dump for today already exists; still refresh the archive copy in
		// case a year was archived after it.
		if err := backupArchives(dir, now); err != nil {
			log.Printf("backup: archives: %v", err)
		}
		return prune(dir)
	}
	cmd := exec.Command(dumpBin(), "--dbname="+dsn, "--no-owner", "--no-acl", "--file="+out)
	cmd.Env = os.Environ()
	output, err := cmd.CombinedOutput()
	if err != nil {
		_ = os.Remove(out)
		msg := strings.TrimSpace(string(output))
		if msg == "" {
			return fmt.Errorf("pg_dump: %w", err)
		}
		return fmt.Errorf("pg_dump: %w: %s", err, msg)
	}
	log.Printf("backup: wrote %s", out)
	if err := backupArchives(dir, now); err != nil {
		log.Printf("backup: archives: %v", err)
	}
	return prune(dir)
}

func prune(dir string) error {
	matches, err := filepath.Glob(filepath.Join(dir, "record-*.sql"))
	if err != nil {
		return err
	}
	sort.Strings(matches)
	if len(matches) <= retain {
		return nil
	}
	for _, p := range matches[:len(matches)-retain] {
		if err := os.Remove(p); err != nil {
			log.Printf("backup: remove %s: %v", p, err)
			continue
		}
		log.Printf("backup: pruned %s", p)
	}
	return nil
}
