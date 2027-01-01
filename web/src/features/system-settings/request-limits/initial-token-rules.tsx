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
import { Plus, Trash2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ApiKeyGroupCombobox } from '@/features/keys/components/api-key-group-combobox'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { TokenLimitsRequest } from '../types'

type Rules = TokenLimitsRequest['initial_tokens']['rules']

type InitialTokenRulesProps = {
  rules: Rules
  groups: string[]
  maximum: number
  onChange: (rules: Rules) => void
}

export function InitialTokenRules(props: InitialTokenRulesProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const used = new Set(props.rules.map((rule) => rule.group))
  const options = [
    { value: '', label: t('Follow user group') },
    ...props.groups.map((group) => ({
      value: group,
      label: group === 'auto' ? `auto · ${t('Auto')}` : group,
    })),
  ]
  const nextGroup = options.find((option) => !used.has(option.value))
  const total = props.rules.reduce((sum, rule) => sum + rule.count, 0)

  const updateRule = (index: number, rule: Rules[number]) => {
    const rules = [...props.rules]
    rules[index] = rule
    props.onChange(rules)
  }

  return (
    <div className='space-y-3'>
      <StaticDataTable
        data={props.rules}
        tableClassName='table-fixed'
        empty={false}
        columns={[
          {
            id: 'group',
            header: t('Token group'),
            cell: (rule, index) => (
              <ApiKeyGroupCombobox
                compact
                ariaLabel={`${t('Token group')} · ${rule.group || t('Follow user group')}`}
                options={options.filter(
                  (option) =>
                    option.value === rule.group || !used.has(option.value)
                )}
                value={rule.group}
                placeholder={rule.group}
                onValueChange={(group) => updateRule(index, { ...rule, group })}
              />
            ),
          },
          {
            id: 'count',
            header: t('Quantity'),
            className: 'w-22 sm:w-32',
            cell: (rule, index) => (
              <Input
                type='number'
                aria-label={t('Quantity')}
                aria-description={rule.group || t('Follow user group')}
                aria-invalid={
                  !Number.isSafeInteger(rule.count) || rule.count < 1
                }
                min={1}
                step={1}
                max={props.maximum}
                value={rule.count || ''}
                onChange={(event) =>
                  updateRule(index, {
                    ...rule,
                    count: Number(event.target.value),
                  })
                }
              />
            ),
          },
          {
            id: 'actions',
            header: <span className='sr-only'>{t('Actions')}</span>,
            className: 'w-12',
            cell: (rule, index) => (
              <Button
                type='button'
                variant='ghost'
                size='icon-sm'
                aria-label={t('Delete')}
                aria-description={rule.group || t('Follow user group')}
                onClick={() =>
                  props.onChange(props.rules.filter((_, i) => i !== index))
                }
              >
                <Trash2 />
              </Button>
            ),
          },
        ]}
      />
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <Button
          type='button'
          size='sm'
          variant='outline'
          disabled={!nextGroup || total >= props.maximum}
          onClick={() => {
            if (!nextGroup) return
            props.onChange([
              ...props.rules,
              { group: nextGroup.value, count: 1 },
            ])
          }}
        >
          <Plus data-icon='inline-start' />
          {t('Add group')}
        </Button>
        <span
          className='text-muted-foreground inline-flex items-center gap-2 text-sm tabular-nums'
          aria-live='polite'
        >
          {t('Initial tokens per user')}
          <Badge variant='secondary'>{formatNumber(total, locale)}</Badge>
        </span>
      </div>
    </div>
  )
}
