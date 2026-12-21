package mirror

import (
	"context"
	"fmt"

	"github.com/m41den/deepwell/internal/db"
)

// GCResult summarizes blobs reclaimed by RunGC.
type GCResult struct {
	DeletedBlobs int64 `json:"deleted_blobs"`
	FreedBytes   int64 `json:"freed_bytes"`
}

// RunGC finds all Blob rows with zero referencing FileEntry rows, atomically
// removes each unreferenced DB record, and deletes the underlying object from
// the configured BlobStore.
func (s *Service) RunGC(ctx context.Context) (*GCResult, error) {
	s.gcMu.Lock()
	defer s.gcMu.Unlock()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var orphans []db.Blob
	if err := s.db.WithContext(ctx).
		Where("NOT EXISTS (SELECT 1 FROM file_entries WHERE file_entries.blob_sha256 = blobs.sha256)").
		Find(&orphans).Error; err != nil {
		return nil, fmt.Errorf("query unreferenced blobs: %w", err)
	}

	result := &GCResult{}
	for _, blob := range orphans {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		// Atomically delete only if still unreferenced to prevent races with concurrent commits.
		res := s.db.WithContext(ctx).
			Where("sha256 = ? AND NOT EXISTS (SELECT 1 FROM file_entries WHERE file_entries.blob_sha256 = ?)",
				blob.SHA256, blob.SHA256).
			Delete(&db.Blob{})
		if res.Error != nil {
			return result, fmt.Errorf("delete unreferenced blob row %s: %w", blob.SHA256, res.Error)
		}
		if res.RowsAffected == 0 {
			continue
		}

		if err := s.store.Delete(ctx, blob.StorageKey); err != nil {
			return result, fmt.Errorf("delete blob object %q: %w", blob.StorageKey, err)
		}

		result.DeletedBlobs++
		result.FreedBytes += blob.Size
	}

	if result.DeletedBlobs > 0 {
		s.logActivity(ctx, db.ActivityLevelInfo, "storage.gc", "",
			fmt.Sprintf("Reclaimed %d unreferenced blob(s) (%d bytes)", result.DeletedBlobs, result.FreedBytes),
			map[string]any{
				"deleted_blobs": result.DeletedBlobs,
				"freed_bytes":   result.FreedBytes,
			})
	}

	return result, nil
}
