package chat

import (
	"context"
	"encoding/json"
	"errors"

	"slimebot/internal/constants"
	"slimebot/internal/tools"
)

type secretRequestResult struct {
	Status string            `json:"status"`
	File   string            `json:"file,omitempty"`
	Files  map[string]string `json:"files,omitempty"`
	Note   string            `json:"note"`
}

func (b *toolCallBatch) handleRequestSecret(ctx context.Context, invocation toolInvocation) (specialToolResult, error) {
	result := secretRequestResult{
		Status: "cancelled",
		Note:   "The user did not provide the secret. Do not ask for it in plain chat.",
	}
	request := invocation.startRequest()
	status := constants.ToolCallStatusRejected
	finish := func(output string) (specialToolResult, error) {
		notifyToolResult(b.callbacks, ToolCallResult{
			ToolCallID: request.ToolCallID, ToolName: request.ToolName, Command: request.Command,
			ModelFuncName: request.ModelFuncName, RequiresApproval: true, Status: status, Output: output,
			Metadata: map[string]string{"secretStatus": result.Status},
		})
		raw, _ := json.Marshal(result)
		return specialToolResult{content: string(raw)}, nil
	}
	spec, err := tools.ParseSecretRequest(request.Params)
	if err != nil || request.Command != "request" {
		result.Note = "Invalid secret request parameters. Specify a label and reason, and use valid optional fields and an HTTP(S) URL."
		status = constants.ToolCallStatusError
		return finish("Invalid secret request.")
	}
	if b.callbacks.OnToolCallStart == nil || b.callbacks.WaitApproval == nil {
		return finish("Secure input is unavailable.")
	}
	request.ReviewStatus = ""
	if err := b.callbacks.OnToolCallStart(request); err != nil {
		return finish("Could not open the secure input request.")
	}
	waitCtx, cancel := manualApprovalContext(ctx)
	defer cancel()
	response, err := b.callbacks.WaitApproval(waitCtx, request.ToolCallID)
	if response != nil {
		defer response.Secrets.Clear()
	}
	if ctx.Err() != nil || b.opts.steering.hasPending() {
		return finish("Secret request cancelled.")
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		result.Status = "timed_out"
		return finish("Secret request timed out.")
	}
	if err != nil || response == nil {
		return finish("Secret request cancelled.")
	}
	if !response.Approved {
		result.Status = "declined"
		return finish("Secret request declined.")
	}
	files, err := b.agent.secrets.save(spec, response.Secrets)
	if response.SecretDone != nil {
		select {
		case response.SecretDone <- err == nil:
		default:
		}
	}
	if err != nil {
		status = constants.ToolCallStatusError
		return finish("Could not save the secret.")
	}
	status = constants.ToolCallStatusCompleted
	result.Status = "saved"
	result.Note = "Read the secret directly from this file in your command (e.g. stdin redirection or command substitution). Do not print or echo its contents."
	if len(spec.Fields) == 0 {
		result.File = files[tools.SecretValueField]
	} else {
		result.Files = files
		if len(files) < len(spec.Fields) {
			result.Note += " Optional fields without a file were left blank. Continue without them."
		}
	}
	return finish("Secret saved securely (local temporary file).")
}
