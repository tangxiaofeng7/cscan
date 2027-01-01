package logic

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type MCPJobKind string

const (
	FingerprintJob  MCPJobKind = "fingerprint"
	ValidationTask  MCPJobKind = "validation"
	ValidationBatch MCPJobKind = "validation-batch"
	jobBindingTTL              = 24 * time.Hour
	jobOwnerPrefix             = "cscan:mcp:job-owner:"
)

func jobOwner(kind MCPJobKind, owner primitive.ObjectID, version int64, id string) string {
	job, err := uuid.Parse(id)
	if err != nil || job == uuid.Nil || job.String() != id || owner.IsZero() || version < 0 {
		return ""
	}
	switch kind {
	case FingerprintJob, ValidationTask, ValidationBatch:
		return string(kind) + ":" + owner.Hex() + ":" + strconv.FormatInt(version, 10)
	}
	return ""
}

// Bind only a server-issued identifier returned to its authenticated creator.
// Neither a poll nor an MCP call can establish, replace or extend ownership.
func BindMCPJob(ctx context.Context, s *svc.ServiceContext, kind MCPJobKind, id string) bool {
	if s == nil || s.MongoDB == nil || s.RedisClient == nil || middleware.GetTokenId(ctx) != "" {
		return false
	}
	role := middleware.GetRole(ctx)
	if role != model.RoleSuperadmin && role != model.RoleAdmin {
		return false
	}
	owner, err := primitive.ObjectIDFromHex(middleware.GetUserId(ctx))
	if err != nil {
		return false
	}
	value := jobOwner(kind, owner, middleware.GetSessionVersion(ctx), id)
	if value == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	cfg, err := model.LoadMCPConfig(ctx, s.MongoDB)
	if err != nil {
		logx.Error("[MCP] job access policy unavailable")
		return false
	}
	if !cfg.Enabled {
		return false
	}
	if role == model.RoleAdmin {
		current, err := s.ConsoleRole(ctx, role)
		if err != nil || current == nil || current.Name != role {
			return false
		}
		cfg.AllowedTools = middleware.MCPAllowedTools(current, cfg.AllowedTools, false)
	}
	if kind == FingerprintJob {
		if !slices.Contains(cfg.AllowedTools, model.MCPBatchProgress) && !slices.Contains(cfg.AllowedTools, model.MCPBatchResult) {
			return false
		}
	} else if !slices.Contains(cfg.AllowedTools, model.MCPValidationResult) {
		return false
	}
	if ok, err := s.RedisClient.SetNX(ctx, jobOwnerPrefix+id, value, jobBindingTTL).Result(); err != nil || !ok {
		logx.Error("[MCP] job owner could not be recorded")
		return false
	}
	return true
}

func OwnsMCPJob(ctx context.Context, client *redis.Client, owner primitive.ObjectID, version int64, kind MCPJobKind, id string) (bool, error) {
	expected := jobOwner(kind, owner, version, id)
	if expected == "" || client == nil {
		return false, nil
	}
	stored, err := client.Get(ctx, jobOwnerPrefix+id).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return stored == expected && err == nil, err
}

// The three readbacks return the native response unchanged. The bridge has
// already confirmed that the caller created the job; the console shows the
// same fields to that user.
func ReadMCPBatchProgress(ctx context.Context, s *svc.ServiceContext, taskID string) (*types.FingerprintBatchProgressResp, error) {
	return NewFingerprintBatchProgressLogic(ctx, s).FingerprintBatchProgress(&types.FingerprintBatchProgressReq{TaskId: taskID})
}

func ReadMCPBatchResult(ctx context.Context, s *svc.ServiceContext, taskID string) (*types.FingerprintBatchResultResp, error) {
	return NewFingerprintBatchResultLogic(ctx, s).FingerprintBatchResult(&types.FingerprintBatchResultReq{TaskId: taskID})
}

// A verification receipt lives in Redis. An unreachable store is reported as
// an error; a missing receipt is a business response for the owner.
func ReadMCPValidation(ctx context.Context, s *svc.ServiceContext, taskID, batchID string) (*types.PocValidationResultQueryResp, error) {
	if s == nil || s.RedisClient == nil || (taskID == "") == (batchID == "") {
		return nil, errors.New("verification receipt unavailable")
	}
	out, err := NewPocValidationResultQueryLogic(ctx, s).PocValidationResultQuery(&types.PocValidationResultQueryReq{
		TaskId: taskID, BatchId: batchID,
	})
	if err != nil || out == nil {
		return nil, err
	}
	if out.Status == "ERROR" {
		return nil, errors.New("verification receipt unavailable")
	}
	return out, nil
}
