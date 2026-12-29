package localconf

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/agardenat/infrai/internal/filelock"
	"github.com/agardenat/infrai/internal/i18n"
)

type Change struct {
	Path     string
	Created  bool
	Migrated []string
	Added    []string
	Filled   []string
	Backup   string
	before   []byte
	after    string
	real     string
	mode     fs.FileMode
}

type Report struct {
	EnvPath string
	Unset   []string
	Changes []Change
	state   string
	saved   []byte
	offered map[string][]string
}

var hasEnvFile = runtime.GOOS != "windows"

func Exists(configPath string) bool {
	_, err := os.Stat(filepath.Join(filepath.Dir(configPath), ModelFile))
	return err == nil
}

func Update(configPath string, dry bool, now time.Time) (*Report, error) {
	dir := filepath.Dir(configPath)
	m, err := Read(dir)
	if err != nil {
		return nil, err
	}
	if m == nil {
		m = &Model{}
	}
	used, err := usedVars(dir)
	if err != nil {
		return nil, err
	}
	if !dry {
		unlock, err := lockLocal(dir)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	rep := newReport(dir, m)
	before := maps.Clone(rep.offered)
	if err := rep.planEnv(m, m.allVars(used)); err != nil {
		return nil, err
	}
	if err := rep.planFiles(dir, m); err != nil {
		return nil, err
	}
	if dry {
		return rep, nil
	}
	for i := range rep.Changes {
		if err := rep.Changes[i].write(now); err != nil {
			return nil, errors.Join(err, rep.Restore())
		}
	}
	if !maps.EqualFunc(before, rep.offered, slices.Equal) {
		return rep, rep.saveState(rep.offered)
	}
	return rep, nil
}

func newReport(dir string, m *Model) *Report {
	r := &Report{EnvPath: filepath.Join(dir, m.envFile()), state: filepath.Join(dir, localDir, ".model.json"), offered: map[string][]string{}}
	if data, err := os.ReadFile(r.state); err == nil {
		r.saved = data
		_ = json.Unmarshal(data, &r.offered)
	}
	return r
}

func lockLocal(dir string) (func(), error) {
	lock, err := filelock.Open(filepath.Join(dir, localDir, ".model.lock"))
	if err != nil {
		return nil, err
	}
	if err := filelock.Lock(lock); err != nil {
		lock.Close()
		return nil, err
	}
	return func() {
		filelock.Unlock(lock)
		lock.Close()
	}, nil
}

func (r *Report) saveState(s map[string][]string) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(r.state, append(data, '\n'), 0o600)
}

func (r *Report) Restore() error {
	var errs []error
	if r.saved != nil {
		errs = append(errs, writeAtomic(r.state, r.saved, 0o600))
	} else if err := os.Remove(r.state); err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, c := range r.Changes {
		switch {
		case c.real == "":
		case c.Created:
			errs = append(errs, os.Remove(c.real))
		default:
			errs = append(errs, writeAtomic(c.real, c.before, c.mode))
			if c.Backup != "" {
				errs = append(errs, os.Remove(c.Backup))
			}
		}
	}
	return errors.Join(errs...)
}

func (r *Report) offer(file string, ids []string) (fresh []string) {
	for _, id := range ids {
		if !slices.Contains(r.offered[file], id) {
			fresh = append(fresh, id)
		}
	}
	if len(fresh) > 0 {
		r.offered[file] = slices.Sorted(slices.Values(append(slices.Clone(r.offered[file]), fresh...)))
	}
	return fresh
}

func (r *Report) planEnv(m *Model, vars []Var) error {
	data, err := os.ReadFile(r.EnvPath)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := string(data)
	if !exists && !hasEnvFile || !exists && len(vars) == 0 {
		r.unset("", vars)
		return nil
	}
	key := filepath.Base(r.EnvPath)
	c := Change{Path: r.EnvPath, Created: !exists, before: data}
	if !exists {
		text = "# " + i18n.T("localconf.env_header") + "\n"
		delete(r.offered, key)
	}
	text, c.Migrated = migrateEnv(text, m.renames(), m.Env.Obsolete)
	present := envNames(text, false)
	var ids []string
	for _, v := range vars {
		ids = append(ids, v.Name)
	}
	fresh := r.offer(key, ids)
	var add []Var
	for _, v := range vars {
		if slices.Contains(fresh, v.Name) && !present[v.Name] {
			add = append(add, v)
			c.Added = append(c.Added, v.Name)
		}
	}
	if len(add) > 0 {
		text = appendEnv(text, add)
	}
	c.after = text
	r.unset(text, vars)
	r.keep(c)
	return nil
}

func (r *Report) unset(text string, vars []Var) {
	set := envNames(text, true)
	for _, v := range vars {
		if !v.Optional && !set[v.Name] && os.Getenv(v.Name) == "" {
			r.Unset = append(r.Unset, v.Name)
		}
	}
}

func (r *Report) keep(c Change) {
	if c.Created || c.after != string(c.before) {
		r.Changes = append(r.Changes, c)
	}
}

func (r *Report) planFiles(dir string, m *Model) error {
	sections := m.sections()
	files := slices.Collect(maps.Keys(sections))
	local, err := filepath.Glob(filepath.Join(dir, localDir, "clients", "*.yaml"))
	if err != nil {
		return err
	}
	for _, f := range append(local, filepath.Join(dir, localDir, mainFile)) {
		if rel, err := filepath.Rel(filepath.Join(dir, localDir), f); err == nil && !slices.Contains(files, rel) {
			files = append(files, rel)
		}
	}
	slices.Sort(files)
	for _, rel := range files {
		path := filepath.Join(dir, localDir, rel)
		data, err := os.ReadFile(path)
		exists := err == nil
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		model := sections[rel]
		if !exists {
			if model == nil {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
				continue
			}
			text, empty, err := newFile(i18n.T("localconf.file_header"), model)
			if err != nil {
				return err
			}
			var ids []string
			for _, a := range missing(model, emptyMap(), nil, "") {
				ids = append(ids, a.path)
			}
			delete(r.offered, rel)
			r.offer(rel, ids)
			r.keep(Change{Path: path, Created: true, Added: empty, after: text})
			continue
		}
		c := Change{Path: path, before: data}
		text := string(data)
		if err := c.migrate(&text, rel, m); err != nil {
			return i18n.E("config.local", path, err)
		}
		if model != nil {
			doc, err := parseDoc(text)
			if err != nil {
				return i18n.E("config.local", path, err)
			}
			all := missing(model, doc.Content[0], nil, "")
			var ids []string
			for _, a := range all {
				ids = append(ids, a.path)
			}
			fresh := r.offer(rel, ids)
			all = slices.DeleteFunc(all, func(a addition) bool { return !slices.Contains(fresh, a.path) })
			if text, c.Added, err = addCommented(text, all); err != nil {
				return i18n.E("config.local", path, err)
			}
		}
		c.after = text
		r.keep(c)
	}
	return nil
}

func (c *Change) migrate(text *string, rel string, m *Model) error {
	for old, news := range m.renames() {
		if ref := "${" + old + "}"; len(news) == 1 && strings.Contains(*text, ref) {
			*text = strings.ReplaceAll(*text, ref, "${"+news[0]+"}")
			c.Migrated = append(c.Migrated, old+" → "+news[0])
		}
	}
	slices.Sort(c.Migrated)
	for _, mv := range append(slices.Clone(builtinMoves), m.Moves...) {
		if ok, _ := filepath.Match(mv.file(), rel); !ok {
			continue
		}
		next, changed, err := applyMove(*text, mv)
		if err != nil {
			return err
		}
		if changed {
			*text = next
			to := mv.To
			if to == "" {
				to = "∅"
			}
			c.Migrated = append(c.Migrated, mv.From+" → "+to)
		}
	}
	return nil
}

func (c *Change) write(now time.Time) error {
	real, mode := c.Path, fs.FileMode(0o600)
	if !c.Created {
		var err error
		if real, err = filepath.EvalSymlinks(c.Path); err != nil {
			return err
		}
		st, err := os.Stat(real)
		if err != nil {
			return err
		}
		mode = st.Mode().Perm()
		if len(c.Migrated) > 0 {
			c.Backup = fmt.Sprintf("%s.bak-%s", c.Path, now.Format("20060102-150405"))
			if err := writeAtomic(c.Backup, c.before, 0o600); err != nil {
				return err
			}
		}
	}
	if err := writeAtomic(real, []byte(c.after), mode); err != nil {
		return err
	}
	c.real, c.mode = real, mode
	return nil
}

func writeAtomic(path string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
