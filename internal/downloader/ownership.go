package downloader

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/anacrolix/torrent/metainfo"
)

type ownedFile struct {
	Path   string `json:"path"`
	Length int64  `json:"length"`
}

type fileClaim struct {
	Folder string      `json:"folder"`
	Hash   string      `json:"hash"`
	Files  []ownedFile `json:"files"`
}

// FileConflictError reports a collision with a claimed or unowned file.
type FileConflictError struct {
	Owner  string
	Path   string
	Folder string
	Err    error
}

func (e *FileConflictError) Error() string {
	if e.Unowned() {
		return e.Err.Error()
	}
	return fmt.Sprintf("%v; owner task %s", e.Err, e.Owner)
}

func (e *FileConflictError) Unwrap() error   { return e.Err }
func (e *FileConflictError) Permanent() bool { return true }
func (e *FileConflictError) ConflictPath() string {
	return e.Path
}
func (e *FileConflictError) Unowned() bool          { return e.Owner == "" }
func (e *FileConflictError) ConflictFolder() string { return e.Folder }

type pathCollisionError struct {
	path string
}

func (e *pathCollisionError) Error() string {
	return fmt.Sprintf("colliding file path %q", e.path)
}

type ownership struct {
	mu     sync.Mutex
	path   string
	claims map[string]fileClaim
}

func openOwnership(dir string) (*ownership, error) {
	o := &ownership{path: filepath.Join(dir, "files.json"), claims: make(map[string]fileClaim)}
	body, err := os.ReadFile(o.path)
	if errors.Is(err, os.ErrNotExist) {
		return o, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &o.claims); err != nil || o.claims == nil {
		return nil, fmt.Errorf("invalid file ownership checkpoint: %v", err)
	}
	if err := validateOwnershipClaims(dir, o.claims); err != nil {
		return nil, err
	}
	return o, nil
}

func validateOwnershipClaims(dir string, claims map[string]fileClaim) error {
	type ownedUse struct {
		owner string
		name  string
		file  bool
	}
	ids := make([]string, 0, len(claims))
	for id := range claims {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	used := make(map[string]ownedUse, len(claims))
	for _, id := range ids {
		claim := claims[id]
		if id == "" || claim.Hash == "" || !filepath.IsAbs(claim.Folder) || overlappingFolders(dir, claim.Folder) {
			return errors.New("invalid file ownership record")
		}
		for _, file := range claim.Files {
			if file.Length < 0 || !filepath.IsLocal(file.Path) {
				return errors.New("invalid owned file")
			}
			parts := strings.Split(file.Path, string(filepath.Separator))
			for _, part := range parts {
				if err := safeComponent(part); err != nil {
					return err
				}
			}
			name := claim.Folder
			for index, part := range parts {
				name = filepath.Join(name, part)
				key := strings.ToLower(name)
				isFile := index == len(parts)-1
				if prior, ok := used[key]; ok {
					if prior.name != name || prior.file || isFile {
						collision := &pathCollisionError{path: prior.name}
						if prior.owner != id {
							return &FileConflictError{Owner: prior.owner, Path: collision.path, Err: collision}
						}
						return collision
					}
					continue
				}
				used[key] = ownedUse{owner: id, name: name, file: isFile}
			}
		}
	}
	return nil
}

func torrentFiles(info *metainfo.Info) ([]diskFile, error) {
	if err := safeComponent(info.BestName()); err != nil {
		return nil, err
	}
	var files []diskFile
	for _, file := range info.UpvertedFiles() {
		parts := append([]string{info.BestName()}, file.BestPath()...)
		for _, part := range parts {
			if err := safeComponent(part); err != nil {
				return nil, err
			}
		}
		if file.Length < 0 || file.TorrentOffset < 0 {
			return nil, errors.New("torrent contains a negative file extent")
		}
		files = append(files, diskFile{filepath.Join(parts...), file.TorrentOffset, file.Length})
	}
	claim := fileClaim{Folder: string(filepath.Separator), Files: ownedFiles(files)}
	if err := validateClaims([]fileClaim{claim}); err != nil {
		return nil, err
	}
	return files, nil
}

func ownedFiles(files []diskFile) []ownedFile {
	result := make([]ownedFile, 0, len(files))
	for _, file := range files {
		result = append(result, ownedFile{file.name, file.length})
	}
	return result
}

func validateClaims(claims []fileClaim) error {
	type pathUse struct {
		name string
		file bool
	}
	used := make(map[string]pathUse)
	for _, claim := range claims {
		for _, file := range claim.Files {
			if file.Length < 0 || !filepath.IsLocal(file.Path) {
				return errors.New("invalid owned file")
			}
			parts := strings.Split(file.Path, string(filepath.Separator))
			for _, part := range parts {
				if err := safeComponent(part); err != nil {
					return err
				}
			}
			for index := range parts {
				name := filepath.Join(claim.Folder, filepath.Join(parts[:index+1]...))
				key := strings.ToLower(name)
				isFile := index == len(parts)-1
				if prior, ok := used[key]; ok && (prior.name != name || prior.file || isFile) {
					return &pathCollisionError{path: prior.name}
				}
				used[key] = pathUse{name, isFile}
			}
		}
	}
	return nil
}

func (o *ownership) conflicts(id string, claim fileClaim) error {
	return conflictingClaims(id, claim, o.claims)
}

func conflictingClaims(id string, claim fileClaim, claims map[string]fileClaim) error {
	if err := validateClaims([]fileClaim{claim}); err != nil {
		return err
	}
	owners := make([]string, 0, len(claims))
	for owner := range claims {
		if owner != id {
			owners = append(owners, owner)
		}
	}
	sort.Strings(owners)
	for _, owner := range owners {
		err := validateClaims([]fileClaim{claim, claims[owner]})
		if err == nil {
			continue
		}
		var collision *pathCollisionError
		if errors.As(err, &collision) {
			return &FileConflictError{Owner: owner, Path: collision.path, Err: err}
		}
		return err
	}
	return nil
}

func (o *ownership) save() error {
	body, err := json.MarshalIndent(o.claims, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(o.path, body)
}

func (o *ownership) reserve(task Task, hash string, files []diskFile) error {
	claim := fileClaim{Folder: task.Folder, Hash: hash, Files: ownedFiles(files)}
	previous, exists := o.claims[task.ID]
	if exists && !reflect.DeepEqual(previous, claim) {
		return errors.New("task file ownership differs from saved metadata")
	}
	if err := o.conflicts(task.ID, claim); err != nil {
		return err
	}
	root, err := checkedRoot(task.Folder)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, file := range files {
		if err := checkPath(root, file.name); err != nil {
			return err
		}
		stat, err := root.Lstat(file.name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if task.Shared && !exists {
			folder, err := resolveConflictFolder(task.Folder)
			if err != nil {
				return err
			}
			opened, err := root.Stat(".")
			if err != nil {
				return err
			}
			resolved, err := os.Stat(folder)
			if err != nil || !os.SameFile(opened, resolved) {
				return errors.New("content folder changed during admission")
			}
			return &FileConflictError{
				Path:   file.name,
				Folder: folder,
				Err:    fmt.Errorf("unowned file already exists: %s", file.name),
			}
		}
		if !stat.Mode().IsRegular() || stat.Size() > file.length {
			return fmt.Errorf("existing file has incompatible type or size: %s", file.name)
		}
		f, err := openPayload(root, file.name, os.O_RDONLY)
		if err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	if exists {
		return nil
	}
	o.claims[task.ID] = claim
	if err := o.save(); err != nil {
		delete(o.claims, task.ID)
		return fmt.Errorf("save file ownership: %w", err)
	}
	return nil
}

func checkedRoot(folder string) (*os.Root, error) {
	if err := checkSavedFolder(folder); err != nil {
		return nil, err
	}
	return os.OpenRoot(folder)
}

// Resolve each component because EvalSymlinks can leave a Windows junction
// unresolved. Destructive recovery must compare the physical destinations.
func resolveConflictFolder(folder string) (string, error) {
	return resolveFolderLinks(filepath.Clean(folder), 0)
}

func resolveFolderLinks(folder string, links int) (string, error) {
	parent := filepath.Dir(folder)
	if parent == folder {
		return filepath.EvalSymlinks(folder)
	}
	resolved, err := resolveFolderLinks(parent, links)
	if err != nil {
		return "", err
	}
	folder = filepath.Join(resolved, filepath.Base(folder))
	stat, err := os.Lstat(folder)
	if errors.Is(err, os.ErrNotExist) {
		return folder, nil
	}
	if err != nil {
		return "", err
	}
	if !isReparse(stat) {
		return filepath.EvalSymlinks(folder)
	}
	if links >= 255 {
		return "", errors.New("too many directory links")
	}
	target, err := os.Readlink(folder)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(resolved, target)
	}
	return resolveFolderLinks(filepath.Clean(target), links+1)
}

func checkFolder(folder string) error {
	stat, err := os.Lstat(folder)
	if err != nil {
		return err
	}
	if isReparse(stat) || !stat.IsDir() {
		return fmt.Errorf("unsafe content directory: %s", folder)
	}
	return nil
}

func checkPath(root *os.Root, name string) error {
	if !filepath.IsLocal(name) {
		return fmt.Errorf("unsafe content path: %s", name)
	}
	parts := strings.Split(name, string(filepath.Separator))
	parent := "."
	for index, part := range parts {
		if err := safeComponent(part); err != nil {
			return err
		}
		dir, err := root.Open(parent)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		entries, readErr := dir.ReadDir(-1)
		closeErr := dir.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return err
		}
		for _, entry := range entries {
			if strings.EqualFold(entry.Name(), part) && entry.Name() != part {
				return fmt.Errorf("case-insensitive content collision: %s", name)
			}
		}
		parent = filepath.Join(parent, part)
		stat, err := root.Lstat(parent)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if isReparse(stat) || index < len(parts)-1 && !stat.IsDir() {
			return fmt.Errorf("unsafe content path: %s", name)
		}
	}
	return nil
}

func openPayload(root *os.Root, name string, flags int) (*os.File, error) {
	if err := checkPath(root, name); err != nil {
		return nil, err
	}
	stat, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() {
		return nil, fmt.Errorf("nonregular payload: %s", name)
	}
	file, err := root.OpenFile(name, flags, 0)
	if err != nil {
		return nil, err
	}
	if err := singleLink(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// deleteUnownedFile holds the same lock as storage admission so a newly claimed
// file cannot be deleted by a stale recovery action.
func (o *ownership) deleteUnownedFile(folder, name string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	canonical, err := resolveConflictFolder(folder)
	if err != nil || !samePath(canonical, folder) {
		return errors.New("download file conflict folder has changed")
	}
	claims := make(map[string]fileClaim, len(o.claims))
	for id, claim := range o.claims {
		claim.Folder, err = resolveConflictFolder(claim.Folder)
		if err != nil {
			return err
		}
		claims[id] = claim
	}
	if err := conflictingClaims("", fileClaim{Folder: folder, Files: []ownedFile{{Path: name}}}, claims); err != nil {
		return err
	}
	root, err := checkedRoot(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := openPayload(root, name, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return root.Remove(name)
}

func (o *ownership) remove(task Task) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	claim, exists := o.claims[task.ID]
	if !exists {
		return nil
	}
	if claim.Folder != task.Folder {
		return errors.New("removal folder differs from owned files")
	}
	root, err := checkedRoot(task.Folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	dirs := make(map[string]bool)
	var failures []error
	for _, file := range claim.Files {
		// A payload the user already deleted still leaves its directories behind.
		for dir := filepath.Dir(file.Path); dir != "."; dir = filepath.Dir(dir) {
			dirs[dir] = true
		}
		f, err := openPayload(root, file.Path, os.O_RDONLY)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = f.Close()
			if err == nil {
				err = root.Remove(file.Path)
			}
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	names := make([]string, 0, len(dirs))
	for dir := range dirs {
		names = append(names, dir)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, dir := range names {
		if err := checkPath(root, dir); err == nil {
			_ = root.Remove(dir)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	return nil
}

func (o *ownership) release(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	claim, exists := o.claims[id]
	if !exists {
		return nil
	}
	delete(o.claims, id)
	if err := o.save(); err != nil {
		o.claims[id] = claim
		return err
	}
	return nil
}

func (o *ownership) files(task Task) ([]ownedFile, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	claim, ok := o.claims[task.ID]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if claim.Folder != task.Folder {
		return nil, errors.New("task folder differs from owned files")
	}
	return append([]ownedFile(nil), claim.Files...), nil
}
