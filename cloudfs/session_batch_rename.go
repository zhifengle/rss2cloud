package cloudfs

import (
	"context"
	"fmt"
)

// BatchRenameInput describes one rename request targeting either Path or ID.
type BatchRenameInput struct {
	Path    string `json:"path,omitempty"`
	ID      string `json:"id,omitempty"`
	NewName string `json:"new_name"`
}

// BatchRenameItem records one planned, applied, or skipped rename item.
type BatchRenameItem struct {
	ID       string `json:"id"`
	ParentID string `json:"parent_id,omitempty"`
	OldName  string `json:"old_name"`
	NewName  string `json:"new_name"`
	Path     string `json:"path,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// BatchRenameResult summarizes a batch rename operation (dry-run or applied).
type BatchRenameResult struct {
	DryRun    bool              `json:"dry_run"`
	Planned   []BatchRenameItem `json:"planned"`
	Applied   []BatchRenameItem `json:"applied"`
	Skipped   []BatchRenameItem `json:"skipped"`
	Conflicts []MoveConflict    `json:"conflicts"`
	Rollback  map[string]string `json:"rollback"`
}

// BatchRename pre-checks name validity, duplicate IDs, target collisions, and
// same-directory rename cycles/chains before sending a single batch rename call.
func (s *Session) BatchRename(ctx context.Context, inputs []BatchRenameInput, dryRun bool) (BatchRenameResult, error) {
	result := BatchRenameResult{
		DryRun:    dryRun,
		Planned:   []BatchRenameItem{},
		Applied:   []BatchRenameItem{},
		Skipped:   []BatchRenameItem{},
		Conflicts: []MoveConflict{},
		Rollback:  map[string]string{},
	}
	if len(inputs) == 0 {
		return result, nil
	}

	br, ok := s.driver.(BatchRenamer)
	if !ok {
		return result, ErrUnsupported
	}

	type resolvedItem struct {
		entry   Entry
		path    string
		newName string
	}

	seenIDs := make(map[string]struct{}, len(inputs))
	conflictingIDs := make(map[string]struct{})
	byParent := make(map[string][]resolvedItem)
	affectedParents := make(map[string]struct{})
	order := make([]resolvedItem, 0, len(inputs))

	for _, in := range inputs {
		if err := validateBaseName(in.NewName); err != nil {
			return result, err
		}
		var (
			entry     Entry
			entryPath string
			err       error
		)
		switch {
		case in.Path != "" && in.ID != "":
			return result, fmt.Errorf("%w: specify either path or id, not both", ErrInvalidPath)
		case in.Path != "":
			entry, entryPath, err = s.Resolve(ctx, in.Path)
		case in.ID != "":
			if in.ID == s.root.ID {
				return result, ErrInvalidPath
			}
			entry, err = s.driver.Stat(ctx, in.ID)
			if err == nil {
				entryPath = "id:" + entry.ID
			}
		default:
			return result, fmt.Errorf("%w: missing path or id", ErrInvalidPath)
		}
		if err != nil {
			return result, err
		}
		if entry.ID == s.root.ID {
			return result, ErrInvalidPath
		}
		if _, dup := seenIDs[entry.ID]; dup {
			conflictingIDs[entry.ID] = struct{}{}
			result.Conflicts = append(result.Conflicts, MoveConflict{
				Source:       entry,
				ConflictKind: classifyConflict(entry, entry),
				Reason:       "duplicate entry id in batch",
			})
			continue
		}
		seenIDs[entry.ID] = struct{}{}

		if entry.Name == in.NewName {
			result.Skipped = append(result.Skipped, BatchRenameItem{
				ID:       entry.ID,
				ParentID: entry.ParentID,
				OldName:  entry.Name,
				NewName:  in.NewName,
				Path:     entryPath,
				Reason:   "name unchanged",
			})
			continue
		}

		ri := resolvedItem{entry: entry, path: entryPath, newName: in.NewName}
		order = append(order, ri)
		byParent[entry.ParentID] = append(byParent[entry.ParentID], ri)
		affectedParents[entry.ParentID] = struct{}{}
	}

	// Pre-check each parent directory for target collisions and swap cycles/chains.
	for parentID, items := range byParent {
		dirEntries, err := s.listDirCached(ctx, Entry{ID: parentID, Type: EntryTypeDirectory})
		if err != nil {
			return result, err
		}
		existingByName := make(map[string]Entry, len(dirEntries))
		for _, e := range dirEntries {
			existingByName[e.Name] = e
		}

		oldNames := make(map[string]Entry, len(items))
		for _, ri := range items {
			oldNames[ri.entry.Name] = ri.entry
		}
		newNameOwner := make(map[string]Entry, len(items))

		for _, ri := range items {
			if other, exists := oldNames[ri.newName]; exists && other.ID != ri.entry.ID {
				conflictingIDs[ri.entry.ID] = struct{}{}
				otherCopy := other
				result.Conflicts = append(result.Conflicts, MoveConflict{
					Source:       ri.entry,
					Existing:     &otherCopy,
					ConflictKind: classifyConflict(ri.entry, other),
					Reason:       fmt.Sprintf("rename cycle or chain with %q in same directory", other.Name),
				})
				continue
			}
			if prev, dup := newNameOwner[ri.newName]; dup {
				conflictingIDs[ri.entry.ID] = struct{}{}
				prevCopy := prev
				result.Conflicts = append(result.Conflicts, MoveConflict{
					Source:       ri.entry,
					Existing:     &prevCopy,
					ConflictKind: classifyConflict(ri.entry, prev),
					Reason:       fmt.Sprintf("duplicate target name %q in same directory", ri.newName),
				})
				continue
			}
			if existing, exists := existingByName[ri.newName]; exists && existing.ID != ri.entry.ID {
				conflictingIDs[ri.entry.ID] = struct{}{}
				existingCopy := existing
				result.Conflicts = append(result.Conflicts, MoveConflict{
					Source:       ri.entry,
					Existing:     &existingCopy,
					ConflictKind: classifyConflict(ri.entry, existing),
					Reason:       fmt.Sprintf("target name %q already exists in directory", ri.newName),
				})
				continue
			}
			newNameOwner[ri.newName] = ri.entry
		}
	}

	nameMap := make(map[string]string, len(order))
	for _, ri := range order {
		if _, conflicted := conflictingIDs[ri.entry.ID]; conflicted {
			continue
		}
		result.Planned = append(result.Planned, BatchRenameItem{
			ID:       ri.entry.ID,
			ParentID: ri.entry.ParentID,
			OldName:  ri.entry.Name,
			NewName:  ri.newName,
			Path:     ri.path,
		})
		nameMap[ri.entry.ID] = ri.newName
		result.Rollback[ri.entry.ID] = ri.entry.Name
	}

	if dryRun {
		return result, nil
	}
	if len(result.Conflicts) > 0 {
		return result, &MoveConflictError{Conflicts: result.Conflicts}
	}
	if len(nameMap) == 0 {
		return result, nil
	}

	if err := br.BatchRename(ctx, nameMap); err != nil {
		return result, err
	}
	s.invalidateCachedDirSet(affectedParents)
	for _, item := range result.Planned {
		s.refreshCwdAfterRename(item.ID, item.Path, item.NewName)
	}
	result.Applied = append(result.Applied, result.Planned...)
	return result, nil
}
