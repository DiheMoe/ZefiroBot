package web

import "time"

type Person struct {
	OpenID     string     `json:"openid"`
	Nickname   string     `json:"nickname"`
	Avatar     string     `json:"avatar"`
	GroupCount int        `json:"group_count"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	HasAccount bool       `json:"has_account"`
	Banned     bool       `json:"banned"`
	SuperUser  bool       `json:"super_user"`
}

const MaxPeople = 50

type People struct {
	People []Person `json:"people"`
	More   bool     `json:"more"`
}

type Membership struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Role       string    `json:"role"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

type PersonDetail struct {
	Person Person       `json:"person"`
	Groups []Membership `json:"groups"`
}

type BanSwitch struct {
	Banned *bool `json:"banned" tstype:"boolean,required"`
}
