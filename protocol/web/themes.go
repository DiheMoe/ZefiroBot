package web

type ThemeTemplate struct {
	Name    string `json:"name"`
	Palette string `json:"palette"`
}

// Palette 为空表示用模板自带的配色。
// Offered 为 false 表示渲染服务里已经没有这个模板或配色，现在的回复用的是默认主题。
// 没有配置渲染服务时 GET image-theme 是 404，网页不能当成出错。
type ImageTheme struct {
	Template  string          `json:"template"`
	Palette   string          `json:"palette"`
	Offered   bool            `json:"offered"`
	Templates []ThemeTemplate `json:"templates"`
	Palettes  []string        `json:"palettes"`
}

type ThemeChange struct {
	Template string `json:"template"`
	Palette  string `json:"palette"`
}
