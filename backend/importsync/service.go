package importsync

import "context"

// Service exposes the watcher to the window: the badge reads Statuses, and
// "Sync now" and a finished import call CheckNow.
type Service struct{ w *Watcher }

func NewService(w *Watcher) *Service { return &Service{w: w} }

func (s *Service) Statuses() []Status { return s.w.Statuses() }

func (s *Service) CheckNow(sourceID int64) Status {
	return s.w.CheckNow(context.Background(), sourceID)
}
