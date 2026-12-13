package domain

type RomRef struct {
	Code      string `json:"code"`
	Source    string `json:"source"`
	Label     string `json:"label"`
	GameURL   string `json:"game_url"`
	FileIndex int    `json:"file_index"`
}

type ResolvedRomResponse struct {
	Code      string          `json:"code"`
	Source    string          `json:"source"`
	Label     string          `json:"label"`
	GameURL   string          `json:"game_url"`
	FileIndex int             `json:"file_index"`
	File      DownloadDetails `json:"file"`
	Game      GameDetails     `json:"game"`
}
