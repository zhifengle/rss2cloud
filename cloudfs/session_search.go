package cloudfs

import "context"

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
