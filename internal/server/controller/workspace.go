package controller

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	workspaceruntime "slimebot/internal/runtime/workspace"
	"slimebot/internal/sandbox"
	sessionsvc "slimebot/internal/services/session"
	"slimebot/internal/services/workspace"
)

func (h *HTTPController) workspaceDirectory(c WebContext) (string, bool) {
	session, err := h.sessions.Get(c.Request().Context(), c.Param("id"))
	if err != nil {
		jsonInternalError(c, err)
		return "", false
	}
	if strings.TrimSpace(session.WorkingDirectory) == "" {
		if cwd := sandbox.WorkingDirectoryFromContext(c.Request().Context()); cwd != "" {
			return cwd, true
		}
		jsonError(c, http.StatusBadRequest, "This session has no working directory.")
		return "", false
	}
	return session.WorkingDirectory, true
}

func (h *HTTPController) workspacePreviewDirectory(c WebContext) (string, bool) {
	if c.Param("id") != "" {
		return h.workspaceDirectory(c)
	}
	directory, err := sessionsvc.ValidateWorkingDirectory(c.Query("workingDirectory"))
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			workspaceResult(c, nil, err)
		} else {
			jsonError(c, http.StatusBadRequest, err.Error())
		}
		return "", false
	}
	return directory, true
}

func workspaceResult(c WebContext, data any, err error) {
	switch {
	case err == nil:
		c.JSON(http.StatusOK, data)
	case errors.Is(err, workspace.ErrGitTimeout):
		jsonError(c, http.StatusGatewayTimeout, err.Error())
	case errors.Is(err, workspace.ErrInvalidPath), errors.Is(err, workspace.ErrNotFile), errors.Is(err, workspace.ErrInvalidGitBranch):
		jsonError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, workspace.ErrGitSwitchRejected), errors.Is(err, workspaceruntime.ErrCheckpointBusy), errors.Is(err, workspaceruntime.ErrCheckpointConflict):
		jsonError(c, http.StatusConflict, err.Error())
	case errors.Is(err, workspace.ErrNotRepository):
		jsonError(c, http.StatusNotFound, err.Error())
	case errors.Is(err, fs.ErrNotExist):
		jsonError(c, http.StatusNotFound, "Workspace path not found.")
	case errors.Is(err, fs.ErrPermission):
		jsonError(c, http.StatusForbidden, "Workspace path is inaccessible.")
	default:
		jsonInternalError(c, err)
	}
}

func workspaceFlag(c WebContext, key string) (bool, bool) {
	raw := c.Query(key)
	if raw == "" {
		return false, true
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		jsonError(c, http.StatusBadRequest, "Invalid "+key+" option.")
		return false, false
	}
	return value, true
}

func (h *HTTPController) WorkspaceGitStatus(c WebContext) {
	if root, ok := h.workspaceDirectory(c); ok {
		data, err := workspace.Status(c.Request().Context(), root)
		workspaceResult(c, data, err)
	}
}

func (h *HTTPController) WorkspaceGitBranches(c WebContext) {
	if directory, ok := h.workspaceDirectory(c); ok {
		data, err := workspace.ListBranches(c.Request().Context(), directory)
		workspaceResult(c, data, err)
	}
}

func (h *HTTPController) SwitchWorkspaceGitBranch(c WebContext) {
	var input struct {
		Branch string `json:"branch"`
	}
	c.Request().Body = http.MaxBytesReader(c.Writer(), c.Request().Body, 8192)
	if !bindJSONOrBadRequest(c, &input, "A local branch is required.") {
		return
	}
	directory, ok := h.workspaceDirectory(c)
	if !ok {
		return
	}
	ctx := c.Request().Context()
	root, err := workspace.GitRoot(ctx, directory)
	if err != nil {
		workspaceResult(c, nil, err)
		return
	}
	releaseSession, err := h.checkpoints.ReserveSessionMaintenance(c.Param("id"))
	if err != nil {
		workspaceResult(c, nil, err)
		return
	}
	defer releaseSession()
	releaseWorkspace, err := h.checkpoints.ReserveWorkspaceBranchSwitch(ctx, root)
	if err != nil {
		workspaceResult(c, nil, err)
		return
	}
	defer releaseWorkspace()
	// Once admitted, let Git finish updating the index and files even if the UI closes.
	if err := workspace.SwitchBranch(context.WithoutCancel(ctx), root, input.Branch); err != nil {
		workspaceResult(c, nil, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *HTTPController) WorkspaceGitDiff(c WebContext) {
	staged, valid := workspaceFlag(c, "staged")
	if !valid {
		return
	}
	if root, ok := h.workspaceDirectory(c); ok {
		data, err := workspace.Diff(c.Request().Context(), root, c.Query("path"), staged, c.Query("oldPath"))
		workspaceResult(c, data, err)
	}
}

func (h *HTTPController) WorkspaceTree(c WebContext) {
	showHidden, valid := workspaceFlag(c, "showHidden")
	if !valid {
		return
	}
	if root, ok := h.workspacePreviewDirectory(c); ok {
		data, err := workspace.OpenTree(root, c.Query("path"), showHidden)
		workspaceResult(c, data, err)
	}
}

func (h *HTTPController) WorkspaceFiles(c WebContext) {
	root := strings.TrimSpace(c.Query("workingDirectory"))
	if c.Param("id") != "" {
		var ok bool
		root, ok = h.workspaceDirectory(c)
		if !ok {
			return
		}
	}
	ctx := c.Request().Context()
	paths, err := workspace.SearchFiles(ctx, root, c.Query("q"))
	if ctx.Err() == nil {
		workspaceResult(c, paths, err)
	}
}

func (h *HTTPController) WorkspaceFile(c WebContext) {
	if root, ok := h.workspacePreviewDirectory(c); ok {
		data, err := workspace.ReadFile(root, c.Query("path"))
		workspaceResult(c, data, err)
	}
}

func (h *HTTPController) WorkspaceImage(c WebContext) {
	session, err := h.sessions.Get(c.Request().Context(), c.Param("id"))
	if err != nil {
		jsonInternalError(c, err)
		return
	}
	maxWidth, _ := strconv.Atoi(strings.TrimSpace(c.Query("w")))
	img, err := workspace.ReadImageFileWithMaxWidth(session.WorkingDirectory, c.Query("path"), maxWidth)
	if err != nil {
		switch {
		case errors.Is(err, workspace.ErrImageTooLarge):
			jsonError(c, http.StatusRequestEntityTooLarge, err.Error())
		case errors.Is(err, workspace.ErrUnsupportedImage):
			jsonError(c, http.StatusUnsupportedMediaType, err.Error())
		default:
			workspaceResult(c, nil, err)
		}
		return
	}
	w := c.Writer()
	w.Header().Set("Content-Type", img.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(img.Data)
}
