package web

import (
	"net/http"

	mcpapp "github.com/DiheMoe/ZefiroBot/internal/app/mcp"
	"github.com/DiheMoe/ZefiroBot/internal/domain/mcp"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeMCP(route, listing func(string, endpoint)) {
	route("GET mcp/servers", h.signedIn(asSuperUser(h, h.MCP.SuperUser, h.mcpServers)))
	route("POST mcp/servers", h.signedIn(asSuperUser(h, h.MCP.SuperUser, withBody(h.addMCPServer))))
	route("PUT mcp/servers/{server}", h.signedIn(asSuperUser(h, h.MCP.SuperUser, withBody(h.updateMCPServer))))
	route("PUT mcp/servers/{server}/enabled", h.signedIn(asSuperUser(h, h.MCP.SuperUser, withBody(h.switchMCPServer))))
	route("DELETE mcp/servers/{server}", h.signedIn(asSuperUser(h, h.MCP.SuperUser, h.deleteMCPServer)))
	route("GET mcp/servers/{server}/tools", h.signedIn(asSuperUser(h, h.MCP.SuperUser, h.mcpTools)))
	listing("POST mcp/servers/{server}/refresh", h.signedIn(asSuperUser(h, h.MCP.SuperUser, h.refreshMCPServer)))
}

func mcpServerOf(s mcp.Server) api.MCPServer {
	return api.MCPServer{
		Name:              s.Name,
		Description:       s.Description,
		URL:               s.URL,
		Headers:           mcp.HeaderNames(s.Headers),
		HeadersUnreadable: s.HeadersUnreadable,
		Enabled:           s.Enabled,
		SuperUserOnly:     s.SuperUserOnly,
		AllowHTTP:         s.AllowHTTP,
		ToolCount:         len(s.Tools),
		SkippedToolCount:  s.Skipped,
		FirstSkippedTool:  s.FirstSkipped,
		RefreshedAt:       optionalTime(s.RefreshedAt),
		RefreshError:      s.RefreshError,
		RefreshFailedAt:   optionalTime(s.RefreshFailedAt),
	}
}

// 名字完全相同的两项要在这里拒绝，因为装进 map 时后一项会盖掉前一项，mcp.CheckHeaders 就看不到重复了。
func headersOf(list []api.MCPHeader) (map[string]string, error) {
	headers := make(map[string]string, len(list))
	for _, h := range list {
		if _, ok := headers[h.Name]; ok {
			return nil, mcp.HeaderTwice(h.Name)
		}
		headers[h.Name] = h.Value
	}
	return headers, nil
}

func (h *handler) mcpServers(w http.ResponseWriter, r *http.Request, su *mcpapp.SuperUser) error {
	servers, err := su.Servers(r.Context())
	if err != nil {
		return err
	}
	out := api.MCPServers{Servers: make([]api.MCPServer, len(servers))}
	for i, s := range servers {
		out.Servers[i] = mcpServerOf(s)
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) addMCPServer(w http.ResponseWriter, r *http.Request, su *mcpapp.SuperUser, req api.NewMCPServer) error {
	headers, err := headersOf(req.Headers)
	if err != nil {
		return err
	}
	s, err := su.AddServer(r.Context(), req.Name, mcpapp.Settings{
		Description:   req.Description,
		URL:           req.URL,
		Headers:       headers,
		SuperUserOnly: req.SuperUserOnly,
		AllowHTTP:     req.AllowHTTP,
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusCreated, mcpServerOf(s))
}

func (h *handler) updateMCPServer(w http.ResponseWriter, r *http.Request, su *mcpapp.SuperUser, req api.MCPServerChange) error {
	name, err := pathValue(r, "server")
	if err != nil {
		return err
	}
	st := mcpapp.Settings{
		Description:   req.Description,
		URL:           req.URL,
		SuperUserOnly: req.SuperUserOnly,
		AllowHTTP:     req.AllowHTTP,
	}
	if req.Headers != nil {
		if st.Headers, err = headersOf(*req.Headers); err != nil {
			return err
		}
	}
	s, err := su.UpdateServer(r.Context(), name, st)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, mcpServerOf(s))
}

func (h *handler) switchMCPServer(w http.ResponseWriter, r *http.Request, su *mcpapp.SuperUser, req api.MCPServerSwitch) error {
	name, err := pathValue(r, "server")
	if err != nil {
		return err
	}
	enabled, err := required(req.Enabled)
	if err != nil {
		return err
	}
	return done(w, su.SetEnabled(r.Context(), name, enabled))
}

func (h *handler) deleteMCPServer(w http.ResponseWriter, r *http.Request, su *mcpapp.SuperUser) error {
	name, err := pathValue(r, "server")
	if err != nil {
		return err
	}
	return done(w, su.DeleteServer(r.Context(), name))
}

func (h *handler) mcpTools(w http.ResponseWriter, r *http.Request, su *mcpapp.SuperUser) error {
	name, err := pathValue(r, "server")
	if err != nil {
		return err
	}
	s, tools, err := su.Tools(r.Context(), name)
	if err != nil {
		return err
	}
	out := api.MCPTools{Server: mcpServerOf(s), Tools: make([]api.MCPTool, len(tools))}
	for i, t := range tools {
		out.Tools[i] = api.MCPTool{Name: t.Name, Definition: t.Definition}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) refreshMCPServer(w http.ResponseWriter, r *http.Request, su *mcpapp.SuperUser) error {
	name, err := pathValue(r, "server")
	if err != nil {
		return err
	}
	tools, err := su.Refresh(r.Context(), name)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.MCPRefreshResult{ToolCount: tools})
}
