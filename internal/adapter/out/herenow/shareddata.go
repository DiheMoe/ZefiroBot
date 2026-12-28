package herenow

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

//go:embed shared-data.js
var sharedDataScript []byte

type manifest struct {
	Collections map[string]collection `json:"collections"`
}

type collection struct {
	Fields map[string]field `json:"fields"`
	Access access           `json:"access"`
	// 访客能改和删，除了 Access 还要写 open。
	PublicMutation string `json:"publicMutation"`
	RateLimit      string `json:"rateLimit"`
}

type field struct {
	Type string `json:"type"`
}

type access struct {
	Read   string `json:"read"`
	Insert string `json:"insert"`
	Update string `json:"update"`
	Delete string `json:"delete"`
}

func withSharedData(files []port.WebsiteFile, shared port.SharedData) ([]port.WebsiteFile, error) {
	if len(shared) == 0 {
		return files, nil
	}
	m := manifest{Collections: map[string]collection{}}
	for name, types := range shared {
		fields := map[string]field{}
		for f, kind := range types {
			fields["f_"+f] = field{Type: kind}
		}
		m.Collections[name] = collection{
			Fields:         fields,
			Access:         access{Read: "public", Insert: "public", Update: "public", Delete: "public"},
			PublicMutation: "open",
			// 默认每个 IP 每小时只能写 10 次。
			RateLimit: "120/minute/ip",
		}
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("编码 here.now 的共享数据配置：%w", err)
	}
	return append(slices.Clone(files),
		port.WebsiteFile{Path: ".herenow/data.json", Data: data},
		port.WebsiteFile{Path: port.SharedDataScript, Data: sharedDataScript},
	), nil
}
