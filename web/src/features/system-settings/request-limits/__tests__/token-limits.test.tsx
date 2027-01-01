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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { TokenLimitSection } from '../token-limit-section'

function Fixture() {
  const [container, setContainer] = useState<HTMLDivElement | null>(null)
  return (
    <>
      <div ref={setContainer} />
      <SettingsPageProvider actionsContainer={container}>
        <TokenLimitSection
          maxUserTokens={5}
          groups={['auto', 'default', 'vip']}
          initialTokens='{"enabled":false,"rules":[{"group":"","count":1}]}'
        />
      </SettingsPageProvider>
    </>
  )
}

function renderSettings() {
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Fixture />
    </QueryClientProvider>
  )
  return {
    toggle: screen.getByRole('switch', {
      name: 'Initial tokens for new users',
    }),
    save: screen.getByRole('button', { name: 'Save token limits' }),
  }
}

describe('Initial token settings', () => {
  test('edits group counts, keeps disabled rules and saves both settings together', async () => {
    const { toggle, save } = renderSettings()
    const user = userEvent.setup()
    expect(toggle).not.toBeChecked()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    await user.click(toggle)
    expect(screen.getByRole('combobox')).toHaveTextContent('Follow user group')
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    await user.click(screen.getAllByRole('combobox')[1])
    expect(
      screen.queryByRole('option', { name: 'Follow user group' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('option', { name: 'vip' }))
    fireEvent.change(
      screen.getAllByRole('spinbutton', { name: 'Quantity' })[1],
      { target: { value: '3' } }
    )
    expect(screen.getByText('Initial tokens per user')).toHaveTextContent('4')
    await user.click(toggle)
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    await user.click(toggle)
    expect(screen.getAllByRole('combobox')[1]).toHaveTextContent('vip')
    await user.click(screen.getAllByRole('button', { name: 'Delete' })[0])
    fireEvent.change(
      screen.getByRole('spinbutton', { name: 'Maximum tokens per user' }),
      { target: { value: '2' } }
    )
    expect(save).toBeDisabled()
    await user.click(toggle)
    expect(save).toBeEnabled()
    await user.click(save)
    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/option/token_limits', {
        max_user_tokens: 2,
        initial_tokens: { enabled: false, rules: [{ group: 'vip', count: 3 }] },
      })
    )
  })

  test('can restore a deleted follow-user rule and correct an empty count', async () => {
    const { toggle, save } = renderSettings()
    const user = userEvent.setup()
    await user.click(toggle)
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    expect(save).toBeDisabled()
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Add at least one initial token rule'
    )
    await user.click(screen.getByRole('button', { name: 'Add group' }))
    const group = screen.getByRole('combobox')
    await user.click(group)
    await user.click(screen.getByRole('option', { name: 'default' }))
    expect(group).toHaveTextContent('default')
    await user.click(group)
    await user.click(screen.getByRole('option', { name: 'Follow user group' }))
    expect(group).toHaveTextContent('Follow user group')
    const count = screen.getByRole('spinbutton', { name: 'Quantity' })
    await user.clear(count)
    expect(save).toBeDisabled()
    await user.type(count, '2')
    await user.click(save)
    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/option/token_limits', {
        max_user_tokens: 5,
        initial_tokens: { enabled: true, rules: [{ group: '', count: 2 }] },
      })
    )
  })

  test('preserves invalid JSON and validates every rule before saving', async () => {
    const { toggle, save } = renderSettings()
    const user = userEvent.setup()
    await user.click(toggle)
    await user.click(screen.getByRole('button', { name: 'JSON Mode' }))
    const editor = screen.getByRole('textbox', { name: 'Token rules' })
    expect(editor).toHaveValue(
      JSON.stringify(
        { enabled: true, rules: [{ group: '', count: 1 }] },
        null,
        2
      )
    )
    fireEvent.input(editor, { target: { value: '{"enabled":' } })
    expect(editor).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByRole('button', { name: 'Visual Mode' })).toBeDisabled()
    expect(toggle).toHaveAttribute('aria-disabled', 'true')
    expect(editor).toHaveValue('{"enabled":')
    for (const [rules, message] of [
      [[], 'Add at least one initial token rule'],
      [[{ count: 1 }], 'Invalid initial token configuration'],
      [[{ group: 'vip', count: 1.5 }], 'Enter a positive integer'],
      [
        [
          { group: '', count: 1 },
          { group: '', count: 2 },
        ],
        'Group name already exists',
      ],
      [[{ group: 'gone', count: 1 }], 'Group gone is unavailable to new users'],
      [
        [
          { group: '', count: 3 },
          { group: 'default', count: 3 },
        ],
        'Initial tokens exceed the maximum tokens per user',
      ],
    ] as const) {
      fireEvent.input(editor, {
        target: { value: JSON.stringify({ enabled: true, rules }) },
      })
      expect(screen.getByRole('alert')).toHaveTextContent(message)
      expect(save).toBeDisabled()
      expect(screen.getByRole('button', { name: 'Visual Mode' })).toBeDisabled()
    }
    expect(api.put).not.toHaveBeenCalled()
    const rules = [
      { group: 'default', count: 2 },
      { group: 'auto', count: 3 },
    ]
    fireEvent.input(editor, {
      target: { value: JSON.stringify({ enabled: true, rules }) },
    })
    await user.click(screen.getByRole('button', { name: 'Visual Mode' }))
    expect(screen.getAllByRole('combobox')[0]).toHaveTextContent('default')
    expect(screen.getAllByRole('combobox')[1]).toHaveTextContent('auto')
    expect(screen.getByRole('button', { name: 'Add group' })).toBeDisabled()
    await user.click(save)
    await waitFor(() =>
      expect(api.put).toHaveBeenCalledWith('/api/option/token_limits', {
        max_user_tokens: 5,
        initial_tokens: { enabled: true, rules },
      })
    )
  })
})
