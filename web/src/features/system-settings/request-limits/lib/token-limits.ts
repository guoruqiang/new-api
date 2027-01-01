/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { TFunction } from 'i18next'
import * as z from 'zod'

import type { TokenLimitsRequest } from '../../types'
import { tryJsonParse } from '../../utils/json-parser'
import { positiveIntegerSchema } from '../../utils/numeric-field'

const initialTokensSchema = z.strictObject({
  enabled: z.boolean(),
  rules: z.array(z.strictObject({ group: z.string(), count: z.number() })),
})

// The visual editor can retain a rule with an invalid count while it is being
// edited. A malformed JSON document must stay in the text editor unchanged.
export function parseInitialTokenDraft(
  raw: string,
  maximum: number,
  groups: string[],
  t: TFunction
): { config?: TokenLimitsRequest['initial_tokens']; error: string } {
  const parsed = tryJsonParse(raw)
  const config = parsed.success
    ? initialTokensSchema.safeParse(parsed.data).data
    : undefined
  const rules = config?.rules ?? []
  const unavailable = rules.find(
    (rule) => rule.group !== '' && !groups.includes(rule.group)
  )
  let error = ''
  if (!parsed.success) {
    error = t('Invalid JSON')
  } else if (
    !config ||
    rules.some((rule) => rule.group.trim() !== rule.group)
  ) {
    error = t('Invalid initial token configuration')
  } else if (config.enabled && !rules.length) {
    error = t('Add at least one initial token rule')
  } else if (
    rules.some((rule) => !Number.isSafeInteger(rule.count) || rule.count < 1)
  ) {
    error = t('Enter a positive integer')
  } else if (new Set(rules.map((rule) => rule.group)).size !== rules.length) {
    error = t('Group name already exists')
  } else if (
    config.enabled &&
    rules.reduce((sum, rule) => sum + rule.count, 0) > maximum
  ) {
    error = t('Initial tokens exceed the maximum tokens per user')
  } else if (config.enabled && unavailable) {
    error = t('Group {{group}} is unavailable to new users', {
      group: unavailable.group,
    })
  }

  return { config, error }
}

export const createTokenLimitSchema = (t: TFunction, groups: string[]) =>
  z
    .object({
      maximum: positiveIntegerSchema(t('Enter a positive integer')),
      policy: z.string(),
    })
    .superRefine((values, ctx) => {
      const { error } = parseInitialTokenDraft(
        values.policy,
        values.maximum,
        groups,
        t
      )
      if (error) {
        ctx.addIssue({ code: 'custom', path: ['policy'], message: error })
      }
    })

export type TokenLimitValues = z.infer<
  ReturnType<typeof createTokenLimitSchema>
>
