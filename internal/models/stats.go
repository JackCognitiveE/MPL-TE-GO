package models

type CategoryStat struct {
	Category string  `json:"category"`
	Total    float64 `json:"total"`
}

type MonthStat struct {
	Month string  `json:"month"`
	Total float64 `json:"total"`
}
