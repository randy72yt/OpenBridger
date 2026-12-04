import { expect, it } from 'vitest'

import { channelSchema } from '../../types'
import {
  buildSettingJSON,
  transformChannelToFormDefaults,
} from '../channel-form'

it.each([undefined, 'token_api', 'krill_web', 'dddai_web'])(
  'preserves the quote endpoint and collection source on channel edits (%s)',
  (source) => {
    const settings = {
      pricing_endpoint: '/alternate/prices',
      supplier_ledger_source: source,
    }
    const channel = channelSchema.parse({
      id: 1,
      type: 1,
      name: 'supplier',
      key: '',
      status: 1,
      created_time: 0,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      setting: JSON.stringify(settings),
    })
    const form = transformChannelToFormDefaults(channel)
    expect(form.supplier_ledger_source).toBe(source ?? 'auto')
    const saved = JSON.parse(buildSettingJSON(form))
    expect(saved.pricing_endpoint).toBe(settings.pricing_endpoint)
    expect(saved.supplier_ledger_source).toBe(source)
  }
)
