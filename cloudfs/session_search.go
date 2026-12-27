package cloudfs

import "context"

// SearchMovePlan holds matched, planned, skipped, and conflicting items for SearchMove.
type SearchMovePlan struct {
	Target    Entry
	Matched   []Entry
	Planned   []Entry
	Skipped   []Entry
	Conflicts []MoveConflict
}

// Search resolves searchRoot as a directory and returns provider search results.
func (s *Session) Search(ctx context.Context, searchRoot, keyword string, opts SearchOptions) ([]Entry, error) {
	root, err := s.resolveTargetDir(ctx, searchRoot)
	if err != nil {
		return nil, err
	}

	searcher, ok := s.driver.(Searcher)
	if !ok {
		return nil, ErrUnsupported
	}
	return searcher.Search(ctx, root.ID, keyword, opts)
}

// PlanSearchMove searches files under searchRoot and pre-checks targetDir conflicts
// without mutating remote state.
func (s *Session) PlanSearchMove(
	ctx context.Context,
	searchRoot, keyword, targetDir string,
	opts SearchOptions,
) (SearchMovePlan, error) {
	target, err := s.resolveTargetDir(ctx, targetDir)
	if err != nil {
		return SearchMovePlan{}, err
	}

	matches, err := s.Search(ctx, searchRoot, keyword, opts)
	if err != nil {
		return SearchMovePlan{}, err
	}

	plan := SearchMovePlan{
		Target:  target,
		Matched: matches,
	}

	seenIDs := make(map[string]struct{}, len(matches))
	candidates := make([]Entry, 0, len(matches))
	for _, match := range matches {
		if match.IsDir() || match.ParentID == target.ID {
			plan.Skipped = append(plan.Skipped, match)
			continue
		}
		if _, ok := seenIDs[match.ID]; ok {
			plan.Skipped = append(plan.Skipped, match)
			continue
		}
		seenIDs[match.ID] = struct{}{}
		candidates = append(candidates, match)
	}

	if len(candidates) == 0 {
		return plan, nil
	}

	targetEntries, err := s.driver.List(ctx, target.ID)
	if err != nil {
		return SearchMovePlan{}, err
	}
	existingByName := make(map[string]Entry, len(targetEntries))
	for _, entry := range targetEntries {
		existingByName[entry.Name] = entry
	}
	seenByName := make(map[string]Entry, len(candidates))

	for _, entry := range candidates {
		if existing, ok := existingByName[entry.Name]; ok {
			existingCopy := existing
			plan.Conflicts = append(plan.Conflicts, MoveConflict{
				Source:       entry,
				Existing:     &existingCopy,
				ConflictKind: classifyConflict(entry, existing),
				Reason:       "target already contains an entry with the same name",
			})
			continue
		}
		if prev, ok := seenByName[entry.Name]; ok {
			prevCopy := prev
			plan.Conflicts = append(plan.Conflicts, MoveConflict{
				Source:       entry,
				Existing:     &prevCopy,
				ConflictKind: classifyConflict(entry, prev),
				Reason:       "duplicate basename among matched files",
			})
			continue
		}
		seenByName[entry.Name] = entry
		plan.Planned = append(plan.Planned, entry)
	}
	return plan, nil
}

// SearchMove searches files under searchRoot and moves matched files into targetDir.
// It pre-checks basename conflicts in targetDir before applying moves.
func (s *Session) SearchMove(
	ctx context.Context,
	searchRoot, keyword, targetDir string,
	opts SearchOptions,
) ([]Entry, error) {
	plan, err := s.PlanSearchMove(ctx, searchRoot, keyword, targetDir, opts)
	if err != nil {
		return nil, err
	}
	return s.ApplySearchMovePlan(ctx, plan)
}

// ApplySearchMovePlan executes a precomputed SearchMovePlan without re-searching.
func (s *Session) ApplySearchMovePlan(ctx context.Context, plan SearchMovePlan) ([]Entry, error) {
	if len(plan.Conflicts) > 0 {
		return nil, &MoveConflictError{Conflicts: plan.Conflicts}
	}
	if len(plan.Planned) == 0 {
		return nil, nil
	}

	results := make([]Entry, 0, len(plan.Planned))
	affectedDirIDs := map[string]struct{}{
		plan.Target.ID: {},
	}
	for _, entry := range plan.Planned {
		moved, err := s.driver.Move(ctx, plan.Target.ID, entry.ID)
		if err != nil {
			if len(results) > 0 {
				return results, &PartialError{Err: err, FailedAt: entry.Name, Applied: results}
			}
			return results, err
		}
		affectedDirIDs[entry.ParentID] = struct{}{}
		results = append(results, moved)
	}
	if len(results) > 0 {
		s.invalidateCachedDirSet(affectedDirIDs)
	}
	return results, nil
}
