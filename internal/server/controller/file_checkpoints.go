package controller

import (
	"context"
	"errors"
	"net/http"

	"slimebot/internal/apperrors"
	"slimebot/internal/runtime/workspace"
)

type fileCheckpointService interface {
	ListFileCheckpoints(context.Context, string) ([]workspace.Checkpoint, error)
	GetFileCheckpoint(context.Context, string, string) (workspace.CheckpointDetail, error)
	DiffFileCheckpoint(context.Context, string, string, string) (workspace.CheckpointDiff, error)
	RollbackFileCheckpoint(context.Context, string, string, string) error
	CheckDeleteFileCheckpoints(string) error
	DeleteFileCheckpoints(string) error
	CancelBackground(string)
	ReserveSessionMaintenance(string) (func(), error)
	ReserveWorkspaceMaintenance(context.Context, string) (func(), error)
	ReserveWorkspaceBranchSwitch(context.Context, string) (func(), error)
}

type sessionFileDiffService interface {
	SessionFileCheckpointSummary(context.Context, string) (workspace.SessionCheckpointSummary, error)
	SessionFileCheckpointDiff(context.Context, string, string) (workspace.CheckpointDiff, error)
	RollbackSessionFileCheckpoint(context.Context, string, string) error
	RollbackFileCheckpointPaths(context.Context, string, string, string, []string) error
}

func (h *HTTPController) SetFileCheckpointService(service fileCheckpointService) {
	h.checkpoints = service
}

func (h *HTTPController) fileCheckpointsReady(c WebContext) bool {
	c.Writer().Header().Set("Cache-Control", "no-store")
	return true
}

func fileCheckpointError(c WebContext, err error) {
	switch {
	case errors.Is(err, workspace.ErrCheckpointMissing), errors.Is(err, apperrors.ErrNotFound):
		jsonError(c, http.StatusNotFound, "File checkpoint or session not found.")
	case errors.Is(err, workspace.ErrCheckpointInvalid):
		jsonError(c, http.StatusBadRequest, "Select undo or restore.")
	case errors.Is(err, workspace.ErrCheckpointBusy), errors.Is(err, workspace.ErrCheckpointConflict):
		jsonError(c, http.StatusConflict, err.Error())
	default:
		jsonInternalError(c, err)
	}
}

func (h *HTTPController) ListFileCheckpoints(c WebContext) {
	if !h.fileCheckpointsReady(c) {
		return
	}
	items, err := h.checkpoints.ListFileCheckpoints(c.Request().Context(), c.Param("id"))
	if err != nil {
		fileCheckpointError(c, err)
		return
	}
	c.JSON(http.StatusOK, map[string]any{"checkpoints": items})
}

func (h *HTTPController) GetFileCheckpoint(c WebContext) {
	if !h.fileCheckpointsReady(c) {
		return
	}
	item, err := h.checkpoints.GetFileCheckpoint(c.Request().Context(), c.Param("id"), c.Param("checkpointId"))
	if err != nil {
		fileCheckpointError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (h *HTTPController) DiffFileCheckpoint(c WebContext) {
	if !h.fileCheckpointsReady(c) {
		return
	}
	if c.Query("path") == "" {
		jsonError(c, http.StatusBadRequest, "A file path is required.")
		return
	}
	item, err := h.checkpoints.DiffFileCheckpoint(c.Request().Context(), c.Param("id"), c.Param("checkpointId"), c.Query("path"))
	if err != nil {
		fileCheckpointError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (h *HTTPController) RollbackFileCheckpoint(c WebContext) {
	if !h.fileCheckpointsReady(c) {
		return
	}
	var input struct {
		Mode  string   `json:"mode"`
		Paths []string `json:"paths,omitempty"`
	}
	c.Request().Body = http.MaxBytesReader(c.Writer(), c.Request().Body, 16384)
	if !bindJSONOrBadRequest(c, &input, "Select undo or restore.") {
		return
	}
	var err error
	if len(input.Paths) > 0 {
		svc, ok := h.checkpoints.(sessionFileDiffService)
		if !ok {
			jsonError(c, http.StatusNotImplemented, "Per-file rollback is unavailable.")
			return
		}
		err = svc.RollbackFileCheckpointPaths(c.Request().Context(), c.Param("id"), c.Param("checkpointId"), input.Mode, input.Paths)
	} else {
		err = h.checkpoints.RollbackFileCheckpoint(c.Request().Context(), c.Param("id"), c.Param("checkpointId"), input.Mode)
	}
	if err != nil {
		fileCheckpointError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *HTTPController) SessionFileCheckpointSummary(c WebContext) {
	if !h.fileCheckpointsReady(c) {
		return
	}
	svc, ok := h.checkpoints.(sessionFileDiffService)
	if !ok {
		jsonError(c, http.StatusNotFound, "File checkpoints are unavailable.")
		return
	}
	summary, err := svc.SessionFileCheckpointSummary(c.Request().Context(), c.Param("id"))
	if err != nil {
		fileCheckpointError(c, err)
		return
	}
	c.JSON(http.StatusOK, summary)
}

func (h *HTTPController) SessionFileCheckpointDiff(c WebContext) {
	if !h.fileCheckpointsReady(c) {
		return
	}
	if c.Query("path") == "" {
		jsonError(c, http.StatusBadRequest, "A file path is required.")
		return
	}
	svc, ok := h.checkpoints.(sessionFileDiffService)
	if !ok {
		jsonError(c, http.StatusNotFound, "File checkpoints are unavailable.")
		return
	}
	item, err := svc.SessionFileCheckpointDiff(c.Request().Context(), c.Param("id"), c.Query("path"))
	if err != nil {
		fileCheckpointError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (h *HTTPController) RollbackSessionFileCheckpoint(c WebContext) {
	if !h.fileCheckpointsReady(c) {
		return
	}
	var input struct {
		Path string `json:"path"`
	}
	c.Request().Body = http.MaxBytesReader(c.Writer(), c.Request().Body, 4096)
	if !bindJSONOrBadRequest(c, &input, "A file path is required.") {
		return
	}
	svc, ok := h.checkpoints.(sessionFileDiffService)
	if !ok {
		jsonError(c, http.StatusNotFound, "File checkpoints are unavailable.")
		return
	}
	if err := svc.RollbackSessionFileCheckpoint(c.Request().Context(), c.Param("id"), input.Path); err != nil {
		fileCheckpointError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
