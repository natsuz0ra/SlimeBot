package repositories

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"slimebot/internal/domain"
)

func contextCalibrationID(provider, model string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(provider) + "\x00" + strings.TrimSpace(model)))
	return hex.EncodeToString(sum[:])
}

// LoadContextCalibration reads a provider/model estimate without creating state.
func (r *Repository) LoadContextCalibration(ctx context.Context, provider, model string) (domain.ContextCalibration, bool, error) {
	var calibration domain.ContextCalibration
	err := r.dbWithContext(ctx).Where("provider = ? AND model = ?", strings.TrimSpace(provider), strings.TrimSpace(model)).Take(&calibration).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.ContextCalibration{}, false, nil
	}
	return calibration, err == nil, err
}

// SaveContextCalibration merges a new observation into the persisted moving
// average and returns the merged ratio and sample count in calibration.
func (r *Repository) SaveContextCalibration(ctx context.Context, calibration *domain.ContextCalibration) error {
	calibration.ID = contextCalibrationID(calibration.Provider, calibration.Model)
	calibration.UpdatedAt = time.Now()
	weight := domain.ContextCalibrationSampleWeight
	return r.dbWithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "provider"}, {Name: "model"}},
		DoUpdates: clause.Assignments(map[string]any{
			"ratio": gorm.Expr(`CASE WHEN context_calibrations.estimator_version = excluded.estimator_version
				THEN context_calibrations.ratio * ? + excluded.ratio * ? ELSE excluded.ratio END`, 1-weight, weight),
			"samples": gorm.Expr(`CASE WHEN context_calibrations.estimator_version = excluded.estimator_version
				THEN context_calibrations.samples + 1 ELSE excluded.samples END`),
			"estimator_version": gorm.Expr("excluded.estimator_version"),
			"updated_at":        calibration.UpdatedAt,
		}),
		Where: clause.Where{Exprs: []clause.Expression{gorm.Expr("excluded.estimator_version >= context_calibrations.estimator_version")}},
	}, clause.Returning{Columns: []clause.Column{{Name: "ratio"}, {Name: "samples"}}}).Create(calibration).Error
}
