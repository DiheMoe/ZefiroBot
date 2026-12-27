package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DiheMoe/ZefiroBot/internal/adapter/out/postgres/internal/query"
	"github.com/DiheMoe/ZefiroBot/internal/app/port"
	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/lib/encryption"
	"github.com/DiheMoe/ZefiroBot/internal/lib/hiddenchar"
	"github.com/DiheMoe/ZefiroBot/internal/lib/truncate"
)

const (
	skippedNameLimit  = 128
	refreshErrorLimit = 500
)

type MCPServers struct {
	pool *pgxpool.Pool
	q    *query.Queries
	box  *encryption.Box
}

func NewMCPServers(pool *pgxpool.Pool, box *encryption.Box) *MCPServers {
	return &MCPServers{pool: pool, q: query.New(pool), box: box}
}

func (m *MCPServers) MCPServers(ctx context.Context) ([]mcp.Server, error) {
	rows, err := m.q.ListMCPServers(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取 MCP 服务：%w", err)
	}
	servers := make([]mcp.Server, len(rows))
	for i, r := range rows {
		servers[i] = mcp.Server{
			ID:              r.ID,
			Name:            r.Name,
			Description:     r.Description,
			URL:             r.Url,
			Enabled:         r.Enabled,
			SuperUserOnly:   r.SuperUserOnly,
			AllowHTTP:       r.AllowHttp,
			Tools:           r.Tools,
			Skipped:         int(r.SkippedTools),
			FirstSkipped:    r.FirstSkippedTool,
			RefreshedAt:     deref(r.RefreshedAt),
			RefreshError:    r.RefreshError,
			RefreshFailedAt: deref(r.RefreshFailedAt),
		}
		m.open(&servers[i], r.Headers)
	}
	return servers, nil
}

func (m *MCPServers) MCPServerExists(ctx context.Context, name string) (bool, error) {
	exists, err := m.q.MCPServerExists(ctx, name)
	if err != nil {
		return false, fmt.Errorf("查找 MCP 服务：%w", err)
	}
	return exists, nil
}

func (m *MCPServers) AddMCPServer(ctx context.Context, s mcp.Server, at time.Time) (mcp.Server, error) {
	sealed, err := m.seal(s)
	if err != nil {
		return mcp.Server{}, err
	}
	id, err := m.q.InsertMCPServer(ctx, query.InsertMCPServerParams{
		Name:          s.Name,
		Description:   s.Description,
		Url:           s.URL,
		Headers:       sealed,
		Enabled:       s.Enabled,
		SuperUserOnly: s.SuperUserOnly,
		AllowHttp:     s.AllowHTTP,
		At:            at,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return mcp.Server{}, port.ErrConflict
	}
	if err != nil {
		return mcp.Server{}, fmt.Errorf("添加 MCP 服务：%w", err)
	}
	s.ID = id
	return s, nil
}

func (m *MCPServers) UpdateMCPServer(ctx context.Context, s mcp.Server, at time.Time) error {
	sealed, err := m.seal(s)
	if err != nil {
		return err
	}
	n, err := m.q.UpdateMCPServer(ctx, query.UpdateMCPServerParams{
		Description:   s.Description,
		Url:           s.URL,
		Headers:       sealed,
		SuperUserOnly: s.SuperUserOnly,
		AllowHttp:     s.AllowHTTP,
		At:            at,
		Name:          s.Name,
	})
	return changedOrNotFound(n, err, "修改 MCP 服务")
}

func (m *MCPServers) SetMCPServerEnabled(ctx context.Context, name string, enabled bool) error {
	n, err := m.q.SetMCPServerEnabled(ctx, query.SetMCPServerEnabledParams{Enabled: enabled, Name: name})
	return changedOrNotFound(n, err, "开关 MCP 服务")
}

func (m *MCPServers) DeleteMCPServer(ctx context.Context, name string) error {
	n, err := m.q.DeleteMCPServer(ctx, name)
	return changedOrNotFound(n, err, "删除 MCP 服务")
}

func (m *MCPServers) MCPTools(ctx context.Context, serverID int64) ([]mcp.Tool, error) {
	rows, err := m.q.ListMCPTools(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("读取 MCP 服务的工具：%w", err)
	}
	tools := make([]mcp.Tool, len(rows))
	for i, r := range rows {
		tools[i] = mcp.Tool{Name: r.Name, Definition: r.Definition}
	}
	return tools, nil
}

// 事务要先写服务这一行，同一个服务的刷新才会在这里排队，否则两次刷新插入同名的工具时，后一次会失败。
func (m *MCPServers) RefreshMCPTools(ctx context.Context, serverID int64, listing mcp.Listing, at time.Time) error {
	names, definitions := make([]string, len(listing.Tools)), make([]string, len(listing.Tools))
	for i, t := range listing.Tools {
		names[i], definitions[i] = t.Name, t.Definition
	}
	err := inTx(ctx, m.pool, func(q *query.Queries) error {
		n, err := q.RecordMCPRefresh(ctx, query.RecordMCPRefreshParams{
			SkippedTools:     int32(listing.Skipped),
			FirstSkippedTool: storable(listing.FirstSkipped, skippedNameLimit),
			RefreshedAt:      &at,
			ID:               serverID,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return port.ErrNotFound
		}
		if err := q.DeleteMCPTools(ctx, serverID); err != nil {
			return err
		}
		return q.InsertMCPTools(ctx, query.InsertMCPToolsParams{ServerID: serverID, Names: names, Definitions: definitions})
	})
	switch {
	case errors.Is(err, port.ErrNotFound):
		return err
	case err != nil:
		return fmt.Errorf("更新 MCP 服务的工具：%w", err)
	}
	return nil
}

func (m *MCPServers) RecordMCPRefreshFailure(ctx context.Context, serverID int64, reason string, at time.Time) error {
	err := m.q.RecordMCPRefreshFailure(ctx, query.RecordMCPRefreshFailureParams{RefreshError: storable(reason, refreshErrorLimit), RefreshFailedAt: &at, ID: serverID})
	if err != nil {
		return fmt.Errorf("记下 MCP 服务刷新失败：%w", err)
	}
	return nil
}

// 没有收下的工具的名字和刷新失败的原因来自服务，可能很长，也可能带着 PostgreSQL 存不下的 NUL。
func storable(text string, limit int) string {
	return truncate.RunesEllipsis(hiddenchar.StripControls(text), limit)
}

// 前缀里的空格不能去掉，因为服务商的名字里不会有空白，这样密文挪到服务商的行里就解不开。
// 服务的名字和地址都要在附加数据里，这样密文挪到别的服务，或者只改了地址，请求头都解不开，凭证不会被发到别的地址。
func mcpHeadersData(s mcp.Server) []byte {
	return []byte("mcp server\x00" + s.Name + "\x00" + s.URL)
}

func (m *MCPServers) seal(s mcp.Server) ([]byte, error) {
	plain, err := json.Marshal(s.Headers)
	if err != nil {
		return nil, fmt.Errorf("编码 MCP 服务 %s 的请求头：%w", s.Name, err)
	}
	return m.box.Seal(plain, mcpHeadersData(s)), nil
}

func (m *MCPServers) open(s *mcp.Server, sealed []byte) {
	plain, err := m.box.Open(sealed, mcpHeadersData(*s))
	if err == nil {
		err = json.Unmarshal(plain, &s.Headers)
	}
	if err != nil {
		s.Headers, s.HeadersUnreadable = nil, true
	}
}

var (
	_ port.MCPStore       = (*MCPServers)(nil)
	_ port.MCPServerNames = (*MCPServers)(nil)
)
