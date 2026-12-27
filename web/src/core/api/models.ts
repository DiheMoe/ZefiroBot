import type { ContextLimits, EffortChange, MemoryDigestSwitch, ModelChange, ModelSelection, NewProvider, Persona, PersonaChange, ProviderChange, ProviderModels, Providers } from './types.gen'
import { request } from './client'
import { ProviderRequestTimeoutSeconds } from './types.gen'

function providerApiPath(name: string): string {
  return `providers/${encodeURIComponent(name)}`
}

export function getProviders(): Promise<Providers> {
  return request('GET', 'providers')
}

export function addProvider(provider: NewProvider): Promise<void> {
  return request('POST', 'providers', { body: provider })
}

export function updateProvider(name: string, change: ProviderChange): Promise<void> {
  return request('PUT', providerApiPath(name), { body: change })
}

export function deleteProvider(name: string): Promise<void> {
  return request('DELETE', providerApiPath(name))
}

export function getProviderModels(name: string): Promise<ProviderModels> {
  return request('GET', `${providerApiPath(name)}/models`, { timeoutSeconds: ProviderRequestTimeoutSeconds })
}

export function getModelSelection(): Promise<ModelSelection> {
  return request('GET', 'model')
}

export type TextModelUse = 'main' | 'compaction' | 'fallback'
export type ModelUse = TextModelUse | 'image'

function modelApiPath(use: ModelUse): string {
  return use === 'main' ? 'model' : `model/${use}`
}

export function selectModel(use: ModelUse, chosen: { provider: string, model: string }): Promise<ModelSelection> {
  return request('PUT', modelApiPath(use), { body: { provider: chosen.provider, model: chosen.model } satisfies ModelChange, timeoutSeconds: ProviderRequestTimeoutSeconds })
}

export function clearModel(use: Exclude<ModelUse, 'main'>): Promise<ModelSelection> {
  return request('DELETE', modelApiPath(use))
}

export function setEffort(effort: string): Promise<ModelSelection> {
  return request('PUT', 'model/effort', { body: { effort } satisfies EffortChange })
}

export function getPersona(): Promise<Persona> {
  return request('GET', 'persona')
}

export function setPersona(text: string): Promise<void> {
  return request('PUT', 'persona', { body: { text } satisfies PersonaChange })
}

export function getContextLimits(): Promise<ContextLimits> {
  return request('GET', 'context-limits')
}

export function setContextLimits(limits: ContextLimits): Promise<void> {
  return request('PUT', 'context-limits', { body: limits })
}

export function getMemoryDigest(): Promise<MemoryDigestSwitch> {
  return request('GET', 'memory-digest')
}

export function switchMemoryDigest(enabled: boolean): Promise<void> {
  return request('PUT', 'memory-digest', { body: { enabled } satisfies MemoryDigestSwitch })
}
