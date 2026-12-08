package llm

import (
	"database/sql"
	"time"

	"stock-predictor/internal/db/repo"
)

// One row per outbound model call, success or failure.
type ApiCallRow struct {
	ConversationID   *string
	Round            *int64
	Endpoint         string
	Trigger          *string
	Purpose          *string
	PromptTemplate   *string
	PromptHash       *string
	RequestJSON      *string
	ResponseJSON     *string
	HTTPStatus       *int64
	PromptTokens     *int64
	CompletionTokens *int64
	LatencyMS        *int64
	ValidatorVerdict *string
	Error            *string
}

func RecordCall(pool *sql.DB, row ApiCallRow) error {
	return repo.For(pool).APICalls.Record(repo.APICallRecord{
		ConversationID: row.ConversationID, Round: row.Round, Endpoint: row.Endpoint,
		Trigger: row.Trigger, Purpose: row.Purpose, PromptTemplate: row.PromptTemplate,
		PromptHash: row.PromptHash, RequestJSON: row.RequestJSON, ResponseJSON: row.ResponseJSON,
		HTTPStatus: row.HTTPStatus, PromptTokens: row.PromptTokens,
		CompletionTokens: row.CompletionTokens, LatencyMS: row.LatencyMS,
		ValidatorVerdict: row.ValidatorVerdict, Error: row.Error,
	}, time.Now())
}

// Delete calls older than days. The audit keeps three months; older rows are the bulk of
// the file and nothing reads them.
func PruneCalls(pool *sql.DB, days int64) (int64, error) {
	cutoff := time.Now().UTC().AddDate(0, 0, -int(days)).Format("2006-01-02T15:04:05.000000000+00:00")
	return repo.For(pool).APICalls.PruneBefore(cutoff)
}
