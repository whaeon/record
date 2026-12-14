package service

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/whaeon/record/internal/model"
)

// Deterministic strategy-text parser.
//
// Pipeline: normalize (full-width, punctuation, Chinese numerals) -> synonym
// canonicalisation -> clause split -> template matching. Unmatched clauses are
// reported (and recorded by the caller) instead of guessed. There is no LLM at
// runtime; the synonym/template tables are curated offline and versioned here.

const ParserVersion = 2

var segmentSplit = regexp.MustCompile(`[,，;；。、\n]+`)

// ParseLexicon carries user-maintained synonyms and whole-clause mappings.
type ParseLexicon struct {
	Synonyms map[string]string
	Clauses  map[string][]model.StrategyCondition
}

func (l *ParseLexicon) sortedSynonyms() []struct{ from, to string } {
	if l == nil || len(l.Synonyms) == 0 {
		return nil
	}
	keys := make([]string, 0, len(l.Synonyms))
	for k := range l.Synonyms {
		keys = append(keys, k)
	}
	// Longest first so overlapping phrases cannot shadow the specific one.
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if len(keys[j]) > len(keys[i]) {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	out := make([]struct{ from, to string }, 0, len(keys))
	for _, k := range keys {
		out = append(out, struct{ from, to string }{k, l.Synonyms[k]})
	}
	return out
}

// synonymPairs canonicalise common paraphrases before template matching.
var synonymPairs = []struct{ from, to string }{
	{"特别处理", "ST"},
	{"st", "ST"},
	{"次新股", "次新"},
	{"新股", "次新"},
	{"涨停板", "涨停"},
	{"封板", "涨停"},
	{"涨板", "涨停"},
	{"连板数", "连板"},
	{"几连板", "连板"},
	{"高开", "开盘涨幅"},
	{"开盘价", "开盘"},
	{"收盘价", "股价"},
	{"价格", "股价"},
	{"自由流通市值", "流通市值"},
	{"流通盘", "流通市值"},
	{"涨跌幅", "涨幅"},
	{"日线", ""},
}

// excludeWords accompany ST/次新/板块等对象表示排除。
var excludeWords = `非|不是|去除|去掉|排除|剔除|不要|避开|规避|不碰|回避|拒绝`

type parseRule struct {
	re    *regexp.Regexp
	build func(m []string) []model.StrategyCondition
}

var parseRules = []parseRule{
	{
		// 近10个交易日区间振幅(%) > 15 / 区间振幅大于15%
		// 同花顺口径：(区间最高-区间最低)/区间前收*100。
		re: regexp.MustCompile(`(?:最近|近)?\s*(\d+)\s*个?(?:交易)?日.{0,8}?区间振幅.{0,8}?(?:>=|≥|>|大于|超过|高于)\s*(\d+(?:\.\d+)?)`),
		build: func(m []string) []model.StrategyCondition {
			n, _ := strconv.Atoi(m[1])
			return []model.StrategyCondition{{
				Field: model.FieldWindowAmplitudePct, Op: "gt", Value: atof(m[2]), Window: n,
			}}
		},
	},
	{
		// 最近10个交易日/日 区间最高价超过区间最低价15%
		// 同花顺口径：折算为区间振幅（分母为区间前收），保证与同花顺选股一致。
		re: regexp.MustCompile(`(?:最近|近)?\s*(\d+)\s*个?(?:交易)?日.*?(?:区间)?(?:最高|高点).*?(?:区间)?(?:最低|低点).*?(\d+(?:\.\d+)?)\s*%`),
		build: func(m []string) []model.StrategyCondition {
			n, _ := strconv.Atoi(m[1])
			return []model.StrategyCondition{{
				Field: model.FieldWindowAmplitudePct, Op: "gt", Value: atof(m[2]), Window: n,
			}}
		},
	},
	{
		// 开盘涨幅大于3个点 / 开盘高于3%
		re: regexp.MustCompile(`开盘(?:涨幅)?\s*(?:大于|超过|高于|>=|≥|>)\s*(\d+(?:\.\d+)?)\s*(?:个点|%)?`),
		build: func(m []string) []model.StrategyCondition {
			op := "gt"
			if hasAny(m[0], "小于", "低于", "不超过", "以下", "以内") {
				op = "lt"
			}
			return []model.StrategyCondition{{Field: model.FieldOpenPct, Op: op, Value: atof(m[1])}}
		},
	},
	{
		// 非ST / 不是ST / 去除ST / 避开ST / 不要ST / ST排除
		re: regexp.MustCompile(`(?:` + excludeWords + `)\s*ST|ST\s*(?:不要|排除|剔除|去除|去掉)`),
		build: func([]string) []model.StrategyCondition {
			return []model.StrategyCondition{{Field: model.FieldIsST, Op: "eq", Value: false}}
		},
	},
	{
		// 非次新 / 不要新股 / 排除次新
		re: regexp.MustCompile(`(?:` + excludeWords + `)\s*次新|次新\s*(?:不要|排除|剔除|去除|去掉)`),
		build: func([]string) []model.StrategyCondition {
			return []model.StrategyCondition{{Field: model.FieldListDays, Op: "gte", Value: 60.0}}
		},
	},
	{
		// 仅主板 / 主板 / 只看沪市主板
		re: regexp.MustCompile(`(?:仅|只|只看|只要)?\s*(?:沪市|深市)?主板`),
		build: func([]string) []model.StrategyCondition {
			return []model.StrategyCondition{{Field: model.FieldBoard, Op: "in", Value: []any{"main"}}}
		},
	},
	{
		// 创业板 / 科创板 / 北交所（正面列出）
		re: regexp.MustCompile(`(?:仅|只|只看|只要)?\s*(创业板|科创板|北交所)`),
		build: func(m []string) []model.StrategyCondition {
			board := map[string]string{"创业板": "gem", "科创板": "star", "北交所": "bse"}[m[1]]
			if board == "" {
				return nil
			}
			return []model.StrategyCondition{{Field: model.FieldBoard, Op: "in", Value: []any{board}}}
		},
	},
	{
		// 开盘不等于涨停价 / 开盘不是涨停 / 开盘非涨停
		re: regexp.MustCompile(`开盘(?:价)?\s*(?:不等于|不是|≠|未达到|没有到)\s*涨停(?:价)?|开盘非涨停`),
		build: func([]string) []model.StrategyCondition {
			return []model.StrategyCondition{{Field: model.FieldOpenLimit, Op: "eq", Value: false}}
		},
	},
	{
		// 自由流通市值大于20亿小于150亿 / 流通市值 20-150 亿
		re: regexp.MustCompile(`(?:自由)?流通市值[^0-9]{0,8}(\d+(?:\.\d+)?)\s*亿?[^0-9]{0,8}(\d+(?:\.\d+)?)?\s*亿?`),
		build: func(m []string) []model.StrategyCondition {
			lo := atof(m[1])
			if m[2] == "" {
				op := "gte"
				if hasAny(m[0], "小于", "低于", "不超过", "不高于", "少于", "以下", "以内") {
					op = "lte"
				}
				return []model.StrategyCondition{{Field: model.FieldFreeFloatCap, Op: op, Value: lo}}
			}
			hi := atof(m[2])
			if lo > hi {
				lo, hi = hi, lo
			}
			return []model.StrategyCondition{{
				Field: model.FieldFreeFloatCap, Op: "between", Value: []any{lo, hi},
			}}
		},
	},
	{
		// 昨日/上一交易日的涨停 / 昨日的涨停板 / 上个交易日未涨停 / 昨天没涨停
		re: regexp.MustCompile(`(?:上一?个?交易日|昨日|昨天)\s*(?:的|是|有)?\s*(未|没有|没|不)?\s*涨停`),
		build: func(m []string) []model.StrategyCondition {
			want := m[1] == ""
			return []model.StrategyCondition{{Field: model.FieldPrevLimitUp, Op: "eq", Value: want}}
		},
	},
	{
		// 股价低于25元 / 股价在25元以下 / 股价≤25 / 价格不超过25元
		re: regexp.MustCompile(`(?:股价|价格)[^0-9]{0,6}(\d+(?:\.\d+)?)\s*元?\s*(?:以下|以内)?|(?:股价|价格)\s*(?:<=|≤|<)\s*(\d+(?:\.\d+)?)`),
		build: func(m []string) []model.StrategyCondition {
			raw := m[1]
			if raw == "" {
				raw = m[2]
			}
			op := "lte"
			if hasAny(m[0], "大于", "高于", "超过", "不低于", "以上") {
				op = "gte"
			}
			return []model.StrategyCondition{{Field: model.FieldClose, Op: op, Value: atof(raw)}}
		},
	},
	{
		// 涨幅大于5% / 涨跌幅超过5个点
		re: regexp.MustCompile(`涨幅[^0-9]{0,6}(\d+(?:\.\d+)?)\s*(?:%|个点)?`),
		build: func(m []string) []model.StrategyCondition {
			op := "gt"
			if hasAny(m[0], "小于", "低于", "不超过", "不高于", "以下", "以内") {
				op = "lt"
			}
			return []model.StrategyCondition{{Field: model.FieldPctChg, Op: op, Value: atof(m[1])}}
		},
	},
	{
		// 连板小于3 / 连板数不超过2 / 连板<3
		re: regexp.MustCompile(`连板[^0-9]{0,6}(\d+)`),
		build: func(m []string) []model.StrategyCondition {
			n, _ := strconv.Atoi(m[1])
			op := "lt"
			if hasAny(m[0], "大于", "高于", "超过", "以上") {
				op = "gt"
			}
			return []model.StrategyCondition{{Field: model.FieldConsecutive, Op: op, Value: float64(n)}}
		},
	},
	{
		// 振幅 5%-15% / 振幅在5到15个点
		re: regexp.MustCompile(`振幅[^0-9]{0,6}(\d+(?:\.\d+)?)\s*(?:%|个点)?[^0-9]{0,6}(\d+(?:\.\d+)?)\s*(?:%|个点)?`),
		build: func(m []string) []model.StrategyCondition {
			lo, hi := atof(m[1]), atof(m[2])
			if lo > hi {
				lo, hi = hi, lo
			}
			return []model.StrategyCondition{{Field: model.FieldAmplitude, Op: "between", Value: []any{lo, hi}}}
		},
	},
}

// hasAny reports whether text contains any of the given words.
func hasAny(text string, words ...string) bool {
	for _, w := range words {
		if strings.Contains(text, w) {
			return true
		}
	}
	return false
}

func atof(raw string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	return v
}

// normalizeText converts full-width punctuation, lowercases latin letters and
// replaces Chinese numerals that carry a unit with Arabic digits.
func normalizeText(detail string, lex *ParseLexicon) string {
	text := strings.NewReplacer(
		"％", "%", "，", ",", "；", ";", "。", ".", "、", ",",
		"（", "(", "）", ")", "：", ":", "～", "~", "—", "-", "－", "-",
	).Replace(detail)
	text = strings.ToLower(text)
	text = normalizeChineseNumbers(text)
	for _, pair := range synonymPairs {
		text = strings.ReplaceAll(text, pair.from, pair.to)
	}
	for _, pair := range lex.sortedSynonyms() {
		text = strings.ReplaceAll(text, pair.from, pair.to)
	}
	return text
}

var chineseNumRe = regexp.MustCompile(`([零〇一二三四五六七八九十百千两]+)(\s*(?:亿|万|元|%|个点|天|日|板))`)
var cnDigits = map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}

// cnToInt parses common Chinese numerals (up to 亿). Returns false when the
// sequence is not a pure numeral.
func cnToInt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	total, section, number := 0, 0, 0
	for _, r := range s {
		if d, ok := cnDigits[r]; ok {
			number = d
			continue
		}
		switch r {
		case '十':
			if number == 0 {
				number = 1
			}
			section += number * 10
			number = 0
		case '百':
			section += number * 100
			number = 0
		case '千':
			section += number * 1000
			number = 0
		case '万':
			section += number
			total += section * 10000
			section, number = 0, 0
		case '亿':
			section += number
			total += section * 100000000
			section, number = 0, 0
		default:
			return 0, false
		}
	}
	return total + section + number, true
}

var cnRangeRe = regexp.MustCompile(`([零〇一二三四五六七八九十百千两]+)(\s*(?:至|到|~|—|-|～)\s*)([零〇一二三四五六七八九十百千两]+)`)

func normalizeChineseNumbers(text string) string {
	// Ranges often put the unit only after the second number (二十至一百五十亿),
	// so convert both sides before the unit-aware pass below.
	text = cnRangeRe.ReplaceAllStringFunc(text, func(seg string) string {
		m := cnRangeRe.FindStringSubmatch(seg)
		if len(m) < 4 {
			return seg
		}
		lo, ok1 := cnToInt(m[1])
		hi, ok2 := cnToInt(m[3])
		if !ok1 || !ok2 {
			return seg
		}
		return strconv.Itoa(lo) + m[2] + strconv.Itoa(hi)
	})
	return chineseNumRe.ReplaceAllStringFunc(text, func(seg string) string {
		m := chineseNumRe.FindStringSubmatch(seg)
		if len(m) < 3 {
			return seg
		}
		if n, ok := cnToInt(m[1]); ok {
			return strconv.Itoa(n) + m[2]
		}
		return seg
	})
}

// ParseStrategyText compiles prose into an IR plus readable conditions and
// warnings for clauses no rule understood. It never fails on unrecognised
// prose: an empty IR is returned together with warnings, and the caller records
// them for later lexicon updates.
func ParseStrategyText(detail string, lex *ParseLexicon) (model.StrategyIR, []string, []string, error) {
	text := normalizeText(detail, lex)
	segments := segmentSplit.Split(text, -1)
	conds := []model.StrategyCondition{}
	warnings := []string{}
	seen := map[string]bool{}
	for _, seg := range segments {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		matched := false
		if lex != nil {
			if mapped, ok := lex.Clauses[seg]; ok && len(mapped) > 0 {
				for _, c := range mapped {
					key := fmt.Sprintf("%s|%s|%v|%d", c.Field, c.Op, c.Value, c.Window)
					if seen[key] {
						continue
					}
					seen[key] = true
					conds = append(conds, c)
				}
				matched = true
			}
		}
		if matched {
			// clause mapping wins over templates
		}
		for _, rule := range parseRules {
			if matched {
				break
			}
			m := rule.re.FindStringSubmatch(seg)
			if m == nil {
				continue
			}
			for _, c := range rule.build(m) {
				key := fmt.Sprintf("%s|%s|%v|%d", c.Field, c.Op, c.Value, c.Window)
				if seen[key] {
					continue
				}
				seen[key] = true
				conds = append(conds, c)
			}
			matched = true
			break
		}
		if !matched {
			warnings = append(warnings, "未识别："+seg)
		}
	}
	ir := model.StrategyIR{Version: model.IRVersion, Logic: "and", Conditions: conds}
	if err := model.ValidateIR(ir); err != nil {
		// Empty or otherwise invalid user prose is not an error: save it, log
		// the warning, and let the UI show that no condition was recognised.
		return model.StrategyIR{Version: model.IRVersion, Logic: "and", Conditions: []model.StrategyCondition{}}, nil, warnings, nil
	}
	return ir, model.ExplainIR(ir), warnings, nil
}

// ParsedStrategy is the outcome of parsing prose and previewing its matches.
type ParsedStrategy struct {
	Detail      string                `json:"detail"`
	Date        string                `json:"date"`
	Parser      string                `json:"parser"`
	IR          model.StrategyIR      `json:"ir"`
	Explanation []string              `json:"explanation"`
	Warnings    []string              `json:"warnings"`
	Preview     model.SelectionResult `json:"preview"`
}

// ParseAndPreview compiles prose and screens the date without writing anything.
func (s *SelectionService) ParseAndPreview(ctx context.Context, detail, date string, lex *ParseLexicon) (ParsedStrategy, error) {
	if date == "" {
		if days := lastTradingDays(time.Now().In(marketLocation), 1); len(days) > 0 {
			date = days[0]
		}
	}
	ir, explanation, warnings, _ := ParseStrategyText(detail, lex)
	preview := model.SelectionResult{Date: date, Status: "computed", Picks: []model.Pick{}}
	if len(ir.Conditions) > 0 {
		res, err := s.Preview(ctx, date, ir)
		if err != nil {
			return ParsedStrategy{}, err
		}
		preview = res
	}
	return ParsedStrategy{
		Detail:      detail,
		Date:        date,
		Parser:      "rule",
		IR:          ir,
		Explanation: explanation,
		Warnings:    warnings,
		Preview:     preview,
	}, nil
}
