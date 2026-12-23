package model

// IndexSummary is one core broad-market index with the latest available quote
// (falling back to the latest daily close when no intraday quote exists).
type IndexSummary struct {
	Symbol    string  `json:"symbol"`
	Name      string  `json:"name"`
	Market    string  `json:"market"`
	SortOrder int     `json:"sort_order"`
	Price     float64 `json:"price"`
	PreClose  float64 `json:"pre_close"`
	Open      float64 `json:"open"`
	High      float64 `json:"high"`
	Low       float64 `json:"low"`
	PctChg    float64 `json:"pct_chg"`
	Volume    float64 `json:"volume"`
	Amount    float64 `json:"amount"`
	QuoteTime string  `json:"quote_time,omitempty"`
	Date      string  `json:"date"`
}

type IndexList struct {
	Date    string         `json:"date"`
	Indices []IndexSummary `json:"indices"`
}

// IndexBar is one daily or 1-minute index bar. Minute bars carry ts and omit
// pre_close/pct_chg; daily bars omit ts. amount is nullable upstream.
type IndexBar struct {
	Date     string   `json:"date"`
	Ts       string   `json:"ts,omitempty"`
	Open     float64  `json:"open"`
	High     float64  `json:"high"`
	Low      float64  `json:"low"`
	Close    float64  `json:"close"`
	PreClose float64  `json:"pre_close,omitempty"`
	PctChg   float64  `json:"pct_chg,omitempty"`
	Volume   float64  `json:"volume"`
	Amount   *float64 `json:"amount"`
}
