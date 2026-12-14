package service

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/whaeon/record/internal/model"
	"github.com/whaeon/record/internal/repository"
)

// RepairDefaultStrategyIR re-parses the prose of strategies that still carry the
// IR migration's default conditions.
//
// Background: strategies created before the executable-IR feature only stored
// their criteria as prose (`current_detail`) and left `params` empty. The
// startup migration compiled the empty params into the canonical defaults, so
// every such strategy screened with the same conditions — from the outside it
// looks like all strategies reuse the first strategy's rules.
//
// The repair only touches rows where:
//   - params were never saved (raw `params` is empty or `{}`), and
//   - the stored IR is byte-identical to the compile of the default params, and
//   - parsing the prose yields a different, non-empty IR.
//
// Everything else is left alone. The repair is idempotent: once a row carries a
// parsed IR it no longer matches the default and is skipped on later startups.
func RepairDefaultStrategyIR(
	ctx context.Context,
	strategies *repository.StrategyRepository,
	metrics *repository.MetricRepository,
) (int, error) {
	list, err := strategies.List(ctx)
	if err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}
	rawParams, err := strategies.RawStrategyParams(ctx)
	if err != nil {
		return 0, err
	}
	defaultJSON, err := json.Marshal(model.CompileIR(model.DefaultStrategyParams()))
	if err != nil {
		return 0, err
	}
	lex := loadParseLexicon(ctx, metrics)
	repaired := 0
	for _, st := range list {
		detail := strings.TrimSpace(st.CurrentDetail)
		if detail == "" {
			continue
		}
		if raw := strings.TrimSpace(rawParams[st.ID]); raw != "" && raw != "{}" {
			// Explicit params win; the IR was derived from them on purpose.
			continue
		}
		currentJSON, merr := json.Marshal(st.IR)
		if merr != nil || string(currentJSON) != string(defaultJSON) {
			continue
		}
		parsed, warnings, _, perr := ParseStrategyText(detail, lex)
		if perr != nil || len(parsed.Conditions) == 0 {
			continue
		}
		parsedJSON, merr := json.Marshal(parsed)
		if merr != nil || string(parsedJSON) == string(defaultJSON) {
			continue
		}
		st.IR = parsed
		st.UpdatedAt = nowISO()
		if uerr := strategies.Update(ctx, &st, nil); uerr != nil {
			return repaired, uerr
		}
		recordParseUnknowns(ctx, metrics, warnings, detail)
		repaired++
		log.Printf("strategy IR repair: #%d %s -> %d conditions", st.ID, st.Name, len(parsed.Conditions))
	}
	return repaired, nil
}
