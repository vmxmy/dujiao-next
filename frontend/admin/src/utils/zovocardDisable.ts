export interface DisableResult {
  requested: number
  withdrawn: number
  disabled: number
  not_disabled_ids: number[]
  outcome: 'none' | 'answered' | 'rejected' | 'uncertain'
  provider_message: string
}

export interface DisableResultText {
  key: 'none' | 'done' | 'partial' | 'rejected' | 'uncertain'
  tone: 'success' | 'warning' | 'error'
  params: Record<string, string | number>
}

export const disableResultText = (result: DisableResult): DisableResultText => {
  switch (result.outcome) {
    case 'none':
      return { key: 'none', tone: 'warning', params: {} }
    case 'answered':
      if (result.disabled === result.withdrawn) return { key: 'done', tone: 'success', params: { disabled: result.disabled } }
      return {
        key: 'partial',
        tone: 'warning',
        params: { withdrawn: result.withdrawn, disabled: result.disabled, rest: result.withdrawn - result.disabled },
      }
    case 'rejected':
      return { key: 'rejected', tone: 'error', params: { withdrawn: result.withdrawn, message: result.provider_message } }
    case 'uncertain':
      return { key: 'uncertain', tone: 'error', params: { withdrawn: result.withdrawn } }
  }
}
