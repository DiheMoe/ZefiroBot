package web

import (
	"net/http"

	"github.com/DiheMoe/ZefiroBot/internal/app/agent"
	"github.com/DiheMoe/ZefiroBot/internal/app/llm"
	"github.com/DiheMoe/ZefiroBot/internal/app/memory"
	agentrules "github.com/DiheMoe/ZefiroBot/internal/domain/agent"
	api "github.com/DiheMoe/ZefiroBot/protocol/web"
)

func (h *handler) routeModels(route, askingProvider func(string, endpoint)) {
	route("GET providers", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.providers)))
	route("POST providers", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.addProvider))))
	route("PUT providers/{provider}", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.updateProvider))))
	route("DELETE providers/{provider}", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.deleteProvider)))
	askingProvider("GET providers/{provider}/models", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.providerModels)))
	route("GET model", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.selection)))
	askingProvider("PUT model", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.selectModel(llm.MainModel)))))
	askingProvider("PUT model/compaction", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.selectModel(llm.CompactionModel)))))
	askingProvider("PUT model/fallback", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.selectModel(llm.FallbackModel)))))
	route("DELETE model/compaction", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.clearModel(llm.CompactionModel))))
	route("DELETE model/fallback", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.clearModel(llm.FallbackModel))))
	route("PUT model/image", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.selectImageModel))))
	route("DELETE model/image", h.signedIn(asSuperUser(h, h.LLM.SuperUser, h.clearImageModel)))
	route("PUT model/effort", h.signedIn(asSuperUser(h, h.LLM.SuperUser, withBody(h.setEffort))))
	route("GET persona", h.signedIn(asSuperUser(h, h.Agent.SuperUser, h.persona)))
	route("PUT persona", h.signedIn(asSuperUser(h, h.Agent.SuperUser, withBody(h.setPersona))))
	route("GET context-limits", h.signedIn(asSuperUser(h, h.Agent.SuperUser, h.contextLimits)))
	route("PUT context-limits", h.signedIn(asSuperUser(h, h.Agent.SuperUser, withBody(h.setContextLimits))))
	route("GET tool-keys", h.signedIn(asSuperUser(h, h.Agent.SuperUser, h.toolKeys)))
	route("PUT tool-keys/{tool}", h.signedIn(asSuperUser(h, h.Agent.SuperUser, withBody(h.setToolKey))))
	route("DELETE tool-keys/{tool}", h.signedIn(asSuperUser(h, h.Agent.SuperUser, h.deleteToolKey)))
	route("GET memory-digest", h.signedIn(asSuperUser(h, h.Memory.SuperUser, h.memoryDigest)))
	route("PUT memory-digest", h.signedIn(asSuperUser(h, h.Memory.SuperUser, withBody(h.setMemoryDigest))))
}

var protocols = map[agentrules.Protocol]string{
	agentrules.Anthropic: api.ProtocolAnthropic,
	agentrules.OpenAI:    api.ProtocolOpenAI,
	agentrules.Google:    api.ProtocolGoogle,
}

func (h *handler) providers(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	views, err := su.Providers(r.Context())
	if err != nil {
		return err
	}
	out := api.Providers{Providers: make([]api.Provider, len(views))}
	for i, v := range views {
		imageModels := make([]string, len(v.ImageModels))
		for j, m := range v.ImageModels {
			imageModels[j] = string(m)
		}
		out.Providers[i] = api.Provider{Name: v.Name, Protocol: protocols[v.Protocol], BaseURL: v.BaseURL, KeyLast4: v.KeyLast4, KeyUnreadable: v.KeyUnreadable, ImageModels: imageModels}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) addProvider(w http.ResponseWriter, r *http.Request, su *llm.SuperUser, req api.NewProvider) error {
	return done(w, su.AddProvider(r.Context(), req.Name, req.Protocol, req.BaseURL, req.APIKey))
}

func (h *handler) updateProvider(w http.ResponseWriter, r *http.Request, su *llm.SuperUser, req api.ProviderChange) error {
	name, err := pathValue(r, "provider")
	if err != nil {
		return err
	}
	return done(w, su.UpdateProvider(r.Context(), name, req.BaseURL, req.APIKey))
}

func (h *handler) deleteProvider(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	name, err := pathValue(r, "provider")
	if err != nil {
		return err
	}
	return done(w, su.DeleteProvider(r.Context(), name))
}

var priceSources = map[llm.PriceSource]string{
	llm.Unpriced:        api.PriceNone,
	llm.PricedManually:  api.PriceManual,
	llm.PricedByCatalog: api.PriceCatalog,
	llm.PriceUnchecked:  api.PriceUnchecked,
}

func (h *handler) providerModels(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	name, err := pathValue(r, "provider")
	if err != nil {
		return err
	}
	lists, _, err := su.Models(r.Context(), name)
	if err != nil {
		return err
	}
	list := lists[0]
	if list.Err != nil {
		return list.Err
	}
	out := api.ProviderModels{Models: make([]api.ListedModel, len(list.Models))}
	for i, m := range list.Models {
		out.Models[i] = api.ListedModel{ID: m.ID, DisplayName: m.DisplayName, ContextWindow: m.ContextWindow, PriceSource: priceSources[m.Source]}
		if m.Source.Priced() {
			out.Models[i].Rates = new(ratesOf(m.Price))
		}
	}
	return reply(w, http.StatusOK, out)
}

var efforts = map[agentrules.Effort]string{
	agentrules.EffortLow:    api.EffortLow,
	agentrules.EffortMedium: api.EffortMedium,
	agentrules.EffortHigh:   api.EffortHigh,
	agentrules.EffortXHigh:  api.EffortXHigh,
	agentrules.EffortMax:    api.EffortMax,
}

func selectionOf(sel llm.ModelSelection) api.ModelSelection {
	out := api.ModelSelection{
		Provider:        sel.Provider,
		Model:           sel.Model,
		Effort:          efforts[sel.Effort],
		EffectiveEffort: efforts[sel.EffectiveEffort],
		PriceSource:     priceSources[sel.PriceSource],
		Verified:        sel.Verified,
		Compaction:      chosenOf(sel.Compaction),
		Fallback:        chosenOf(sel.Fallback),
		Image:           api.ChosenImageModel{Provider: sel.Image.Provider, Model: string(sel.Image.Model)},
	}
	if sel.PriceSource.Priced() {
		out.Rates = new(ratesOf(sel.Price.Rates))
		for _, t := range sel.Price.Tiers {
			out.Tiers = append(out.Tiers, api.PriceTier{AboveTokens: t.Above, Rates: ratesOf(t.Rates)})
		}
	}
	return out
}

func chosenOf(m llm.ChosenModel) api.ChosenModel {
	out := api.ChosenModel{
		Provider:    m.Provider,
		Model:       m.Model,
		PriceSource: priceSources[m.PriceSource],
		Verified:    m.Verified,
	}
	if m.PriceSource.Priced() {
		out.Rates = new(ratesOf(m.Price.Rates))
	}
	return out
}

func (h *handler) selection(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	sel, err := su.Selection(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, selectionOf(sel))
}

func (h *handler) selectModel(use llm.ModelUse) func(http.ResponseWriter, *http.Request, *llm.SuperUser, api.ModelChange) error {
	return func(w http.ResponseWriter, r *http.Request, su *llm.SuperUser, req api.ModelChange) error {
		sel, err := su.SelectModel(r.Context(), use, req.Provider, req.Model)
		if err != nil {
			return err
		}
		return reply(w, http.StatusOK, selectionOf(sel))
	}
}

func (h *handler) clearModel(use llm.ModelUse) superUserHandler[*llm.SuperUser] {
	return func(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
		sel, err := su.ClearModel(r.Context(), use)
		if err != nil {
			return err
		}
		return reply(w, http.StatusOK, selectionOf(sel))
	}
}

func (h *handler) selectImageModel(w http.ResponseWriter, r *http.Request, su *llm.SuperUser, req api.ModelChange) error {
	sel, err := su.SelectImageModel(r.Context(), req.Provider, agentrules.ImageModel(req.Model))
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, selectionOf(sel))
}

func (h *handler) clearImageModel(w http.ResponseWriter, r *http.Request, su *llm.SuperUser) error {
	sel, err := su.ClearImageModel(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, selectionOf(sel))
}

func (h *handler) setEffort(w http.ResponseWriter, r *http.Request, su *llm.SuperUser, req api.EffortChange) error {
	if req.Effort == nil {
		return errMalformed
	}
	effort, ok := effortNamed(*req.Effort)
	if !ok {
		return agentrules.ErrEffort
	}
	sel, err := su.SetEffort(r.Context(), effort)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, selectionOf(sel))
}

func effortNamed(name string) (agentrules.Effort, bool) {
	if name == "" {
		return "", true
	}
	for e, n := range efforts {
		if n == name {
			return e, true
		}
	}
	return "", false
}

func (h *handler) persona(w http.ResponseWriter, r *http.Request, su *agent.SuperUser) error {
	text, err := su.Persona(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.Persona{Text: text})
}

// 没写人设时不能当成清空，因为清空以后原来的人设在网页上就找不回来了。
func (h *handler) setPersona(w http.ResponseWriter, r *http.Request, su *agent.SuperUser, req api.PersonaChange) error {
	if req.Text == nil {
		return errMalformed
	}
	return done(w, su.SetPersona(r.Context(), *req.Text))
}

func (h *handler) contextLimits(w http.ResponseWriter, r *http.Request, su *agent.SuperUser) error {
	limit, keep, err := su.ContextLimits(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.ContextLimits{LimitTokens: limit, KeepTokens: keep})
}

func (h *handler) setContextLimits(w http.ResponseWriter, r *http.Request, su *agent.SuperUser, req api.ContextLimits) error {
	return done(w, su.SetContextLimits(r.Context(), req.LimitTokens, req.KeepTokens))
}

func (h *handler) memoryDigest(w http.ResponseWriter, r *http.Request, su *memory.SuperUser) error {
	enabled, err := su.MemoryDigest(r.Context())
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, api.MemoryDigestSwitch{Enabled: &enabled})
}

func (h *handler) setMemoryDigest(w http.ResponseWriter, r *http.Request, su *memory.SuperUser, req api.MemoryDigestSwitch) error {
	enabled, err := required(req.Enabled)
	if err != nil {
		return err
	}
	return done(w, su.SetMemoryDigest(r.Context(), enabled))
}

func (h *handler) toolKeys(w http.ResponseWriter, r *http.Request, su *agent.SuperUser) error {
	views, err := su.ToolKeys(r.Context())
	if err != nil {
		return err
	}
	out := api.ToolKeys{Keys: make([]api.ToolKey, len(views))}
	for i, v := range views {
		out.Keys[i] = api.ToolKey{Tool: v.Tool, Service: v.Service, KeyLast4: v.KeyLast4, KeyUnreadable: v.KeyUnreadable}
	}
	return reply(w, http.StatusOK, out)
}

func (h *handler) setToolKey(w http.ResponseWriter, r *http.Request, su *agent.SuperUser, req api.ToolKeyChange) error {
	tool, err := pathValue(r, "tool")
	if err != nil {
		return err
	}
	return done(w, su.SetToolKey(r.Context(), tool, req.Service, req.APIKey))
}

func (h *handler) deleteToolKey(w http.ResponseWriter, r *http.Request, su *agent.SuperUser) error {
	tool, err := pathValue(r, "tool")
	if err != nil {
		return err
	}
	return done(w, su.DeleteToolKey(r.Context(), tool))
}
