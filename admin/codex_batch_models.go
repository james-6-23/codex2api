package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/codex2api/database"
	"github.com/codex2api/security"
	"github.com/gin-gonic/gin"
)

type batchCodexModelsRequest struct {
	batchAccountIDsRequest
	Action string    `json:"action"`
	Models *[]string `json:"models"`
}

func (req *batchCodexModelsRequest) validate() error {
	if (req.IDs == nil) == (req.Selector == nil) {
		return errors.New("请提供 ids 或 selector，且只能选择一种")
	}
	if req.Selector != nil && !strings.EqualFold(strings.TrimSpace(req.Selector.Channel), database.UpstreamChannelCodex) {
		return errors.New("selector.channel 必须为 codex")
	}
	if req.IDs != nil {
		if len(*req.IDs) == 0 {
			return errors.New("ids 不能为空")
		}
		for _, id := range *req.IDs {
			if id <= 0 {
				return errors.New("账号 ID 必须为正整数")
			}
		}
	}
	switch req.Action {
	case "set":
		if req.Models == nil {
			return errors.New("设置名单请提供 models，清空名单请显式传入 []")
		}
		models, err := normalizeCodexModelList(*req.Models)
		if err != nil {
			return err
		}
		if len(models) == 0 && len(*req.Models) != 0 {
			return errors.New("清空名单请显式传入 models: []")
		}
		req.Models = &models
	case "sync":
		if req.Models != nil {
			return errors.New("从上游同步时请省略 models")
		}
	default:
		return errors.New("action 必须为 set 或 sync")
	}
	return nil
}

// BatchCodexModels snapshots the list selection once. Retrying with failed IDs
// touches only those accounts, including when the original selection spanned pages.
func (h *Handler) BatchCodexModels(c *gin.Context) {
	var req batchCodexModelsRequest
	decoder := json.NewDecoder(c.Request.Body)
	// A misspelled selector field must not broaden an operation to the whole pool.
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		writeError(c, http.StatusBadRequest, "请求格式错误或包含不支持的字段")
		return
	}
	if err := req.validate(); err != nil {
		writeError(c, http.StatusBadRequest, err.Error())
		return
	}
	if h.db == nil || h.store == nil {
		writeError(c, http.StatusServiceUnavailable, "账号存储不可用")
		return
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	var ids []int64
	if req.Selector != nil {
		selectorCtx, stop := context.WithTimeout(ctx, 15*time.Second)
		selected, err := h.resolveAccountOperationSelector(selectorCtx, req.Selector)
		stop()
		if err != nil {
			writeError(c, http.StatusBadRequest, security.SanitizeLog(err.Error()))
			return
		}
		ids = selected
	} else {
		ids = uniqueAccountIDs(*req.IDs)
	}

	state := batchOperationEvent{Type: "start", Action: "batch_codex_models", Total: len(ids)}
	stream := c.Query("stream") == "true"
	if stream {
		setupSSE(c)
		if !sendSSEJSON(c, state) {
			return
		}
	}
	var results []batchOperationEvent
	if !stream {
		results = make([]batchOperationEvent, 0, len(ids))
	}
	for event := range h.runBatchCodexModels(ctx, req, ids) {
		state.Current++
		if event.Status == "success" {
			state.Success++
		} else {
			state.Failed++
		}
		event.Type, event.Action = "progress", state.Action
		event.Current, event.Total = state.Current, state.Total
		event.Success, event.Failed = state.Success, state.Failed
		if stream {
			if ctx.Err() == nil && !sendSSEJSON(c, event) {
				cancel()
			}
		} else {
			results = append(results, event)
		}
	}
	// A disconnected writer may have committed updates before the context was canceled.
	if len(ids) > 0 {
		h.invalidateAccountSnapshotCaches()
	}
	if ctx.Err() != nil {
		return
	}
	state.Type = "complete"
	if stream {
		sendSSEJSON(c, state)
	} else {
		writeLocalizedJSON(c, http.StatusOK, struct {
			batchOperationEvent
			Results []batchOperationEvent `json:"results"`
		}{state, results})
	}
}

func (h *Handler) runBatchCodexModels(ctx context.Context, req batchCodexModelsRequest, ids []int64) <-chan batchOperationEvent {
	concurrency := min(len(ids), 4, max(1, h.store.GetUsageProbeConcurrency()))
	results := make(chan batchOperationEvent, concurrency)
	jobs := make(chan int64)
	var workers sync.WaitGroup
	for range concurrency {
		workers.Go(func() {
			for id := range jobs {
				if ctx.Err() != nil {
					return
				}
				event := h.applyBatchCodexModels(ctx, req, id)
				select {
				case results <- event:
				case <-ctx.Done():
					return
				}
			}
		})
	}
	go func() {
	dispatch:
		for _, id := range ids {
			select {
			case jobs <- id:
			case <-ctx.Done():
				break dispatch
			}
		}
		close(jobs)
		workers.Wait()
		close(results)
	}()
	return results
}

func (h *Handler) applyBatchCodexModels(ctx context.Context, req batchCodexModelsRequest, id int64) batchOperationEvent {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	event := batchOperationEvent{AccountID: id, Status: "failed"}
	fail := func(status int, message string) batchOperationEvent {
		event.HTTPStatus, event.Message, event.Error = status, message, message
		return event
	}
	row, err := h.db.GetAccountByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return fail(http.StatusNotFound, "账号不存在或已删除")
	}
	if err != nil {
		return fail(http.StatusInternalServerError, "读取账号失败")
	}
	event.AccountName, event.AccountEmail = row.Name, row.GetCredential("email")
	if !row.IsNativeCodexModelRow() {
		return fail(http.StatusBadRequest, "仅支持原生 Codex 账号")
	}
	if req.Action == "set" {
		if err := h.saveManualCodexModelsByID(ctx, id, *req.Models); err != nil {
			return fail(http.StatusInternalServerError, "保存模型名单失败："+security.SanitizeLog(err.Error()))
		}
		event.Message = fmt.Sprintf("已设置 %d 个支持模型", len(*req.Models))
		if len(*req.Models) == 0 {
			event.Message = "已清空账号名单，恢复继承套餐规则"
		}
	} else {
		account := h.store.FindByID(id)
		if isAgentIdentityCredentialRow(row) {
			return fail(http.StatusBadRequest, "签名账号不支持从上游同步模型清单")
		}
		if account == nil || !isCodexOAuthAccount(account) || account.GetAccessToken() == "" {
			return fail(http.StatusConflict, "账号缺少可用访问令牌，请刷新后重试")
		}
		models, err := h.syncAndSaveCodexModels(ctx, account)
		if err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, database.ErrCodexModelsChanged) {
				status = http.StatusConflict
			} else if errors.Is(err, context.DeadlineExceeded) {
				status = http.StatusGatewayTimeout
			}
			return fail(status, "同步模型名单失败："+security.SanitizeLog(err.Error()))
		}
		event.Message = fmt.Sprintf("已从上游同步并保存 %d 个模型", len(models))
	}
	event.Status, event.HTTPStatus = "success", http.StatusOK
	return event
}
