// Only older records without an explicit mode infer it from the selection.
export function readTemplateSelection(config) {
  const saved = config ?? {}
  const mode = saved.mode ?? (saved.nucleiSelectAll || saved.customPocSelectAll ||
    saved.nucleiTemplateIds?.length || saved.customPocIds?.length ? 'manual' : 'auto')
  const selected = mode === 'manual' ? saved : {}
  return {
    pocscanMode: mode,
    pocscanNucleiTemplateIds: [...(selected.nucleiTemplateIds ?? [])],
    pocscanCustomPocIds: [...(selected.customPocIds ?? [])],
    pocscanNucleiTemplates: [],
    pocscanCustomPocs: []
  }
}
