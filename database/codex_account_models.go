package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const (
	CodexModelsManual   = "manual"
	CodexModelsUpstream = "upstream"
)

var ErrCodexModelsChanged = errors.New("账号凭据或模型设置已更新，请重新同步")

type CodexAccountModelState struct {
	Models     []string
	Source     string
	Revision   int64
	Generation int64
}

func (r *AccountRow) IsNativeCodexModelRow() bool {
	if r == nil {
		return false
	}
	platform, typ := strings.ToLower(strings.TrimSpace(r.Platform)), strings.ToLower(strings.TrimSpace(r.Type))
	upstream := strings.ToLower(strings.TrimSpace(r.GetCredential("upstream_type")))
	return (platform == "" || platform == "openai") && (typ == "" || typ == "oauth") && (upstream == "" || upstream == "codex")
}

func (r *AccountRow) CodexModelState() CodexAccountModelState {
	models := r.GetCredentialStringSlice("models")
	source := ""
	if len(models) != 0 {
		source = CodexModelsManual
		if r.GetCredential("models_source") == CodexModelsUpstream {
			source = CodexModelsUpstream
		}
	}
	revision, _ := r.GetCredentialInt64("models_revision")
	return CodexAccountModelState{Models: models, Source: source, Revision: revision, Generation: r.CredentialGeneration}
}

// A nil observation is an explicit manual edit. Upstream observations must still
// refer to the credential and model revision that preceded their network request.
func (db *DB) SaveCodexAccountModels(ctx context.Context, id int64, models []string, observed *CodexAccountModelState, overwriteManual bool, freeOnly bool) (state CodexAccountModelState, saved bool, err error) {
	err = db.withWriteTx(ctx, func(tx *sql.Tx) error {
		query := `SELECT COALESCE(platform,''),COALESCE(type,''),credentials,credential_generation FROM accounts
			WHERE id=$1 AND deleted_at IS NULL AND status <> 'deleted' AND COALESCE(error_message,'') <> 'deleted'`
		if !db.isSQLite() {
			query += " FOR UPDATE"
		}
		var row AccountRow
		var raw any
		if err := tx.QueryRowContext(ctx, query, id).Scan(&row.Platform, &row.Type, &raw, &row.CredentialGeneration); err != nil {
			return err
		}
		row.Credentials = decodeCredentials(raw)
		if !row.IsNativeCodexModelRow() {
			return errors.New("账号不是 Codex 原生账号")
		}
		state = row.CodexModelState()
		source := CodexModelsManual
		if observed != nil {
			if len(models) == 0 {
				return errors.New("上游模型清单为空")
			}
			if strings.EqualFold(strings.TrimSpace(row.GetCredential("auth_mode")), "agentIdentity") {
				return errors.New("Agent Identity 账号无法拉取 OAuth 模型清单")
			}
			if !overwriteManual && (state.Source == CodexModelsManual || (freeOnly && !strings.EqualFold(strings.TrimSpace(row.GetCredential("plan_type")), "free"))) {
				return nil
			}
			if state.Generation != observed.Generation || state.Revision != observed.Revision {
				return ErrCodexModelsChanged
			}
			source = CodexModelsUpstream
			if source == state.Source && slices.Equal(state.Models, models) {
				saved = true
				return nil
			}
		}
		if len(models) == 0 {
			source = ""
		}
		state.Models, state.Source, state.Revision = models, source, state.Revision+1
		encoded, err := json.Marshal(models)
		if err != nil {
			return err
		}
		// Only replace the three owned keys; token and identity changes retain their own generation.
		update := `UPDATE accounts SET credentials=jsonb_set(jsonb_set(jsonb_set(credentials,'{models}',$1::jsonb),'{models_source}',to_jsonb($2::text)),'{models_revision}',to_jsonb($3::bigint)), updated_at=CURRENT_TIMESTAMP WHERE id=$4`
		if db.isSQLite() {
			update = `UPDATE accounts SET credentials=json_set(credentials,'$.models',json($1),'$.models_source',$2,'$.models_revision',$3), updated_at=CURRENT_TIMESTAMP WHERE id=$4`
		}
		if _, err := tx.ExecContext(ctx, update, string(encoded), source, state.Revision, id); err != nil {
			return err
		}
		saved = true
		return nil
	})
	return state, saved && err == nil, err
}
