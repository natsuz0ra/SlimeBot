package repositories

import (
	"context"
	"testing"

	"slimebot/internal/domain"
)

func TestSaveContextCalibrationMergesObservationsAndResetsLegacyVersion(t *testing.T) {
	repo := New(NewSQLiteDBTest(t, "context_calibration_merge"))
	ctx := context.Background()
	if err := repo.SaveContextCalibration(ctx, &domain.ContextCalibration{Provider: "openai", Model: "model", Ratio: 1.897, Samples: 730}); err != nil {
		t.Fatal(err)
	}
	first := domain.ContextCalibration{Provider: "openai", Model: "model", Ratio: 1.25, Samples: 1, EstimatorVersion: 1}
	if err := repo.SaveContextCalibration(ctx, &first); err != nil {
		t.Fatal(err)
	}
	if first.Ratio != 1.25 || first.Samples != 1 {
		t.Fatalf("legacy calibration carried over: %+v", first)
	}
	// Both sessions submit observations independently of the ratio they loaded.
	second := domain.ContextCalibration{Provider: "openai", Model: "model", Ratio: 0.75, Samples: 1, EstimatorVersion: 1}
	if err := repo.SaveContextCalibration(ctx, &second); err != nil {
		t.Fatal(err)
	}
	if second.Ratio != 1.125 || second.Samples != 2 {
		t.Fatalf("save did not return the merged calibration: %+v", second)
	}
	if err := repo.SaveContextCalibration(ctx, &domain.ContextCalibration{Provider: "openai", Model: "model", Ratio: 1.897, Samples: 1}); err != nil {
		t.Fatal(err)
	}
	calibration, found, err := repo.LoadContextCalibration(ctx, "openai", "model")
	if err != nil || !found {
		t.Fatalf("calibration missing: found=%v err=%v", found, err)
	}
	if calibration.Ratio != second.Ratio || calibration.Samples != second.Samples || calibration.EstimatorVersion != 1 {
		t.Fatalf("unexpected merged calibration: %+v", calibration)
	}
}
