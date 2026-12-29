package cloudfs

import (
	"context"
	"path"
	"sort"
)

// FlattenOptions controls flatten execution behaviour.
type FlattenOptions struct {
	DryRun        bool
	KeepEmptyDirs bool
}

// FlattenMove describes one future move from a nested path into the target dir.
type FlattenMove struct {
	Source Entry
}

// FlattenResult is the result model for the flatten composite command.
type FlattenResult struct {
	Target          Entry
	PlannedMoves    []FlattenMove
	PlannedRemovals []Entry
	Moved           []Entry
	RemovedDirs     []Entry
}

type flattenDirPlan struct {
	entry    Entry
	path     string
	depth    int
	hadFiles bool
	hasFiles bool
}

type flattenPlan struct {
	files []Entry
	dirs  []flattenDirPlan
}

// Flatten expands descendant files into the target directory and optionally
// removes emptied descendant directories bottom-up.
func (s *Session) Flatten(ctx context.Context, target string, opts FlattenOptions) (FlattenResult, error) {
	result := FlattenResult{}

	targetDir, targetPath, err := s.Resolve(ctx, target)
	if err != nil {
		return result, err
	}
	if !targetDir.IsDir() {
		return result, ErrNotDirectory
	}
	result.Target = targetDir

	targetEntries, err := s.listDirCached(ctx, targetDir)
	if err != nil {
		return result, err
	}
	sort.Slice(targetEntries, func(i, j int) bool {
		return targetEntries[i].Name < targetEntries[j].Name
	})

	plan := flattenPlan{}
	for _, entry := range targetEntries {
		if !entry.IsDir() {
			continue
		}
		subPlan, err := s.buildFlattenPlan(ctx, entry, path.Join(targetPath, entry.Name), 1)
		if err != nil {
			return result, err
		}
		plan.files = append(plan.files, subPlan.files...)
		plan.dirs = append(plan.dirs, subPlan.dirs...)
	}

	result.PlannedMoves = make([]FlattenMove, 0, len(plan.files))
	for _, file := range plan.files {
		result.PlannedMoves = append(result.PlannedMoves, FlattenMove{Source: file})
	}
	if !opts.KeepEmptyDirs {
		result.PlannedRemovals = make([]Entry, 0, len(plan.dirs))
		for _, dir := range plan.dirs {
			if !dir.hasFiles {
				continue
			}
			result.PlannedRemovals = append(result.PlannedRemovals, dir.entry)
		}
	}

	if err := checkFlattenConflicts(targetEntries, plan.files); err != nil {
		return result, err
	}
	if opts.DryRun {
		return result, nil
	}

	result.Moved = make([]Entry, 0, len(plan.files))
	affectedDirIDs := map[string]struct{}{
		targetDir.ID: {},
	}
	if bm, ok := s.driver.(BatchMover); ok && len(plan.files) > 0 {
		for start := 0; start < len(plan.files); start += DefaultBatchChunkSize {
			end := start + DefaultBatchChunkSize
			if end > len(plan.files) {
				end = len(plan.files)
			}
			chunk := plan.files[start:end]
			ids := make([]string, len(chunk))
			for i, f := range chunk {
				ids[i] = f.ID
			}
			if err := bm.MoveBatch(ctx, targetDir.ID, ids); err != nil {
				s.invalidateCachedDirSet(affectedDirIDs)
				return result, err
			}
			for _, f := range chunk {
				moved := f
				moved.ParentID = targetDir.ID
				affectedDirIDs[f.ParentID] = struct{}{}
				result.Moved = append(result.Moved, moved)
			}
		}
	} else {
		for _, file := range plan.files {
			moved, err := s.driver.Move(ctx, targetDir.ID, file.ID)
			if err != nil {
				s.invalidateCachedDirSet(affectedDirIDs)
				return result, err
			}
			affectedDirIDs[file.ParentID] = struct{}{}
			result.Moved = append(result.Moved, moved)
		}
	}

	// Invalidate affected directories right after moves so empty-dir checks see fresh state.
	if len(result.Moved) > 0 {
		s.invalidateCachedDirSet(affectedDirIDs)
	}

	if opts.KeepEmptyDirs {
		return result, nil
	}

	// Group candidate directories by depth descending so child directories are
	// removed before their parents are checked for emptiness.
	byDepth := make(map[int][]flattenDirPlan)
	depths := make([]int, 0)
	for _, dir := range plan.dirs {
		if !dir.hasFiles {
			continue
		}
		if _, exists := byDepth[dir.depth]; !exists {
			depths = append(depths, dir.depth)
		}
		byDepth[dir.depth] = append(byDepth[dir.depth], dir)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(depths)))

	result.RemovedDirs = make([]Entry, 0, len(plan.dirs))
	rmAffected := make(map[string]struct{})
	defer func() {
		if len(rmAffected) > 0 {
			s.invalidateCachedDirSet(rmAffected)
		}
	}()

	bd, hasBatchDelete := s.driver.(BatchDeleter)
	for _, depth := range depths {
		levelDirs := byDepth[depth]
		emptyDirs := make([]flattenDirPlan, 0, len(levelDirs))
		for _, dir := range levelDirs {
			entries, err := s.driver.List(ctx, dir.entry.ID)
			if err != nil {
				return result, err
			}
			if len(entries) != 0 {
				continue
			}
			emptyDirs = append(emptyDirs, dir)
		}
		if len(emptyDirs) == 0 {
			continue
		}
		if hasBatchDelete {
			for start := 0; start < len(emptyDirs); start += DefaultBatchChunkSize {
				end := start + DefaultBatchChunkSize
				if end > len(emptyDirs) {
					end = len(emptyDirs)
				}
				chunk := emptyDirs[start:end]
				ids := make([]string, len(chunk))
				for i, d := range chunk {
					ids[i] = d.entry.ID
				}
				if err := bd.DeleteBatch(ctx, ids); err != nil {
					return result, err
				}
				for _, d := range chunk {
					rmAffected[d.entry.ParentID] = struct{}{}
					rmAffected[d.entry.ID] = struct{}{}
					result.RemovedDirs = append(result.RemovedDirs, d.entry)
					s.invalidateCwdIfAffected(d.entry.ID, d.path)
				}
			}
			continue
		}
		for _, d := range emptyDirs {
			if err := s.driver.Delete(ctx, d.entry.ID); err != nil {
				return result, err
			}
			rmAffected[d.entry.ParentID] = struct{}{}
			rmAffected[d.entry.ID] = struct{}{}
			result.RemovedDirs = append(result.RemovedDirs, d.entry)
			s.invalidateCwdIfAffected(d.entry.ID, d.path)
		}
	}

	return result, nil
}

func (s *Session) buildFlattenPlan(ctx context.Context, dir Entry, dirPath string, depth int) (flattenPlan, error) {
	entries, err := s.listDirCached(ctx, dir)
	if err != nil {
		return flattenPlan{}, err
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name < entries[j].Name
	})

	plan := flattenPlan{}
	hadFiles := false
	hasFiles := false
	for _, entry := range entries {
		if entry.IsDir() {
			subPlan, err := s.buildFlattenPlan(ctx, entry, path.Join(dirPath, entry.Name), depth+1)
			if err != nil {
				return flattenPlan{}, err
			}
			plan.files = append(plan.files, subPlan.files...)
			plan.dirs = append(plan.dirs, subPlan.dirs...)
			if len(subPlan.files) > 0 {
				hasFiles = true
			}
			continue
		}
		hadFiles = true
		hasFiles = true
		plan.files = append(plan.files, entry)
	}

	plan.dirs = append(plan.dirs, flattenDirPlan{entry: dir, path: dirPath, depth: depth, hadFiles: hadFiles, hasFiles: hasFiles})
	return plan, nil
}

func checkFlattenConflicts(targetEntries, plannedFiles []Entry) error {
	reservedNames := make(map[string]struct{}, len(targetEntries)+len(plannedFiles))
	for _, entry := range targetEntries {
		reservedNames[entry.Name] = struct{}{}
	}
	for _, entry := range plannedFiles {
		if _, ok := reservedNames[entry.Name]; ok {
			return ErrAlreadyExists
		}
		reservedNames[entry.Name] = struct{}{}
	}
	return nil
}
