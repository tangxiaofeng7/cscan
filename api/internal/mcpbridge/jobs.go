package mcpbridge

import (
	"context"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Personal tools act for the credential holder only. Jobs have a creator
// but no organization relation, so they are restricted to owner checks.
// Each handler returns the native console response for that holder.
type personalSource struct {
	owns       func(context.Context, identity, logic.MCPJobKind, string) (bool, error)
	progress   func(context.Context, string) (*types.FingerprintBatchProgressResp, error)
	result     func(context.Context, string) (*types.FingerprintBatchResultResp, error)
	validation func(context.Context, string, string) (*types.PocValidationResultQueryResp, error)
	search     func(context.Context, *types.OnlineSearchReq) (*types.OnlineSearchResp, error)
	preview    func(context.Context, *types.ChunkPreviewReq) (*types.ChunkPreviewResp, error)
}

func personalReads(s *svc.ServiceContext) personalSource {
	return personalSource{
		owns: func(ctx context.Context, p identity, kind logic.MCPJobKind, id string) (bool, error) {
			return logic.OwnsMCPJob(ctx, s.RedisClient, p.user, p.session, kind, id)
		},
		progress: func(ctx context.Context, id string) (*types.FingerprintBatchProgressResp, error) {
			return logic.ReadMCPBatchProgress(ctx, s, id)
		},
		result: func(ctx context.Context, id string) (*types.FingerprintBatchResultResp, error) {
			return logic.ReadMCPBatchResult(ctx, s, id)
		},
		validation: func(ctx context.Context, task, batch string) (*types.PocValidationResultQueryResp, error) {
			return logic.ReadMCPValidation(ctx, s, task, batch)
		},
		search: func(ctx context.Context, req *types.OnlineSearchReq) (*types.OnlineSearchResp, error) {
			return logic.NewOnlineAPILogic(ctx, s).Search(req)
		},
		preview: func(ctx context.Context, req *types.ChunkPreviewReq) (*types.ChunkPreviewResp, error) {
			return logic.NewChunkPreviewLogic(ctx, s).ChunkPreview(req)
		},
	}
}

func (j personalSource) authorize(ctx context.Context, kind logic.MCPJobKind, id string) error {
	if j.owns == nil {
		return unavailable
	}
	ok, err := j.owns(ctx, caller(ctx), kind, id)
	if err != nil {
		return unavailable
	}
	if !ok {
		return denied
	}
	return nil
}

type jobResult[T any] struct {
	Scope string `json:"scope"`
	Data  T      `json:"data"`
}

type jobInput struct {
	TaskID  string `json:"taskId,omitempty"`
	BatchID string `json:"batchId,omitempty"`
}

// A credential cannot substitute an organization ID, a different job kind
// or a second identifier. Describe the same constraints to external clients.
func jobSchema(validation bool) map[string]any {
	id := map[string]any{
		"type": "string", "description": "Server-issued UUID for an existing job owned by the credential holder.",
		"pattern": "^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$",
	}
	props := map[string]any{"taskId": id}
	schema := map[string]any{
		"type": "object", "properties": props, "additionalProperties": false,
		"minProperties": 1, "maxProperties": 1,
	}
	if validation {
		props["batchId"] = id
	} else {
		schema["required"] = []string{"taskId"}
	}
	return schema
}

func registerJobs(server *mcp.Server, s *service) {
	registerSchema(server, model.MCPBatchProgress,
		"Read the holder's existing fingerprint batch by taskId. Returns status, total, completed and matched counts and the validated URL.",
		jobSchema(false), s.personal.readProgress())
	registerSchema(server, model.MCPBatchResult,
		"Read the full result of the holder's existing fingerprint batch by taskId. Returns status, counts, the validated URL and every matched fingerprint with its name, origin and matched conditions.",
		jobSchema(false), s.personal.readResult())
	registerSchema(server, model.MCPValidationResult,
		"Read the full result of a validation owned by the credential holder. Supply either taskId or batchId. Returns status, counts and every verified rule with severity, matched URL, details and output.",
		jobSchema(true), s.personal.readValidation)
}

func batchStatus(status string) bool {
	switch status {
	case "running", "completed", "failed", "stopped", "stopping":
		return true
	}
	return false
}

func validationStatus(status string) bool {
	switch status {
	case "PENDING", "RUNNING", "STARTED", "PAUSED", "FAILURE", "TIMEOUT", "CANCELED", "STOPPED", "REVOKED", "SUCCESS", "PARTIAL":
		return true
	}
	return false
}

func (j personalSource) readProgress() func(context.Context, jobInput) (jobResult[*types.FingerprintBatchProgressResp], []string, error) {
	return func(ctx context.Context, in jobInput) (jobResult[*types.FingerprintBatchProgressResp], []string, error) {
		var out jobResult[*types.FingerprintBatchProgressResp]
		if in.TaskID == "" || in.BatchID != "" {
			return out, nil, denied
		}
		if err := j.authorize(ctx, logic.FingerprintJob, in.TaskID); err != nil {
			return out, nil, err
		}
		resp, err := j.progress(ctx, in.TaskID)
		if err != nil || resp == nil {
			return out, nil, unavailable
		}
		if resp.Code != 0 {
			out.Scope, out.Data = "owner", resp
			return out, nil, nil
		}
		if resp.TaskId != in.TaskID || !batchStatus(resp.Status) || resp.Total < 0 || resp.Completed < 0 || resp.Matched < 0 {
			return out, nil, denied
		}
		out.Scope, out.Data = "owner", resp
		return out, nil, nil
	}
}

func (j personalSource) readResult() func(context.Context, jobInput) (jobResult[*types.FingerprintBatchResultResp], []string, error) {
	return func(ctx context.Context, in jobInput) (jobResult[*types.FingerprintBatchResultResp], []string, error) {
		var out jobResult[*types.FingerprintBatchResultResp]
		if in.TaskID == "" || in.BatchID != "" {
			return out, nil, denied
		}
		if err := j.authorize(ctx, logic.FingerprintJob, in.TaskID); err != nil {
			return out, nil, err
		}
		resp, err := j.result(ctx, in.TaskID)
		if err != nil || resp == nil {
			return out, nil, unavailable
		}
		if resp.Code != 0 {
			out.Scope, out.Data = "owner", resp
			return out, nil, nil
		}
		if resp.TaskId != in.TaskID || !batchStatus(resp.Status) || resp.Total < 0 || resp.Matched < 0 {
			return out, nil, denied
		}
		out.Scope, out.Data = "owner", resp
		return out, nil, nil
	}
}

func (j personalSource) readValidation(ctx context.Context, in jobInput) (jobResult[*types.PocValidationResultQueryResp], []string, error) {
	var out jobResult[*types.PocValidationResultQueryResp]
	if (in.TaskID == "") == (in.BatchID == "") {
		return out, nil, denied
	}
	kind, id := logic.ValidationTask, in.TaskID
	if in.BatchID != "" {
		kind, id = logic.ValidationBatch, in.BatchID
	}
	if err := j.authorize(ctx, kind, id); err != nil {
		return out, nil, err
	}
	resp, err := j.validation(ctx, in.TaskID, in.BatchID)
	if err != nil || resp == nil {
		return out, nil, unavailable
	}
	if resp.CompletedCount < 0 || resp.TotalCount < resp.CompletedCount ||
		(resp.Status != "NOT_FOUND" && !validationStatus(resp.Status)) {
		return out, nil, denied
	}
	out.Scope, out.Data = "owner", resp
	return out, nil, nil
}
