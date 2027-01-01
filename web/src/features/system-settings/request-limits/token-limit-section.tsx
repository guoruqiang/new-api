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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Code2, Palette } from 'lucide-react'
import { useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { JsonCodeEditor } from '@/components/json-code-editor'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { requireServerSuccess } from '@/lib/server-error-message'

import { updateTokenLimits } from '../api'
import {
  SettingsControlGroup,
  SettingsForm,
  SettingsSwitchField,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { formatJsonForEditor } from '../content/utils'
import type { TokenLimitsRequest } from '../types'
import { safeNumberFieldProps } from '../utils/numeric-field'
import { InitialTokenRules } from './initial-token-rules'
import {
  createTokenLimitSchema,
  parseInitialTokenDraft,
  type TokenLimitValues,
} from './lib/token-limits'

type TokenLimitSectionProps = {
  maxUserTokens: number
  initialTokens: string
  groups: string[]
}

export function TokenLimitSection(props: TokenLimitSectionProps) {
  const { t } = useTranslation()
  const [jsonMode, setJsonMode] = useState(false)
  const queryClient = useQueryClient()
  const update = useMutation({
    mutationFn: async (request: TokenLimitsRequest) =>
      requireServerSuccess(await updateTokenLimits(request)),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['system-options'] })
      toast.success(t('Setting updated successfully'))
    },
  })
  const form = useForm<TokenLimitValues>({
    resolver: zodResolver(createTokenLimitSchema(t, props.groups)),
    mode: 'onChange',
    values: {
      maximum: props.maxUserTokens,
      policy: formatJsonForEditor(props.initialTokens),
    },
  })
  const [maximum, raw] = useWatch({
    control: form.control,
    name: ['maximum', 'policy'],
  })
  const { config, error } = parseInitialTokenDraft(
    raw,
    maximum,
    props.groups,
    t
  )
  const onSave = form.handleSubmit(({ maximum }) => {
    if (!config || update.isPending) return
    update.mutate({ max_user_tokens: maximum, initial_tokens: config })
  })

  return (
    <SettingsSection title={t('Token Limits')}>
      <Form {...form}>
        <SettingsForm onSubmit={onSave}>
          <SettingsPageFormActions
            onSave={onSave}
            isSaving={update.isPending}
            isSaveDisabled={Boolean(error) || !form.formState.isValid}
            saveLabel='Save token limits'
          />
          <FormField
            control={form.control}
            name='maximum'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Maximum tokens per user')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    step={1}
                    {...safeNumberFieldProps(field)}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'Maximum number of tokens each user can create. Default 1000. Setting too large may affect performance.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='policy'
            render={({ field }) => (
              <SettingsControlGroup>
                <SettingsSwitchField
                  controlId='initial-tokens'
                  checked={config?.enabled ?? false}
                  disabled={!config}
                  onCheckedChange={(enabled) => {
                    if (!config) return
                    field.onChange(
                      JSON.stringify({ ...config, enabled }, null, 2)
                    )
                    if (!enabled) setJsonMode(false)
                  }}
                  label={t('Initial tokens for new users')}
                  description={t(
                    'Automatically create API tokens for new users. Existing accounts are unaffected.'
                  )}
                />
                {(config?.enabled || jsonMode || Boolean(error)) && (
                  <>
                    <div className='flex flex-wrap items-center justify-between gap-2'>
                      <span className='text-sm font-medium'>
                        {t('Token rules')}
                      </span>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        disabled={!config || (jsonMode && Boolean(error))}
                        onClick={() => setJsonMode(!jsonMode)}
                      >
                        {jsonMode || !config ? (
                          <>
                            <Palette />
                            {t('Visual Mode')}
                          </>
                        ) : (
                          <>
                            <Code2 />
                            {t('JSON Mode')}
                          </>
                        )}
                      </Button>
                    </div>
                    {jsonMode || !config ? (
                      <>
                        <JsonCodeEditor
                          name={field.name}
                          value={field.value}
                          onChange={field.onChange}
                          onBlur={field.onBlur}
                          textareaRef={field.ref}
                          ariaLabel={t('Token rules')}
                          aria-invalid={Boolean(error)}
                        />
                        <p className='text-muted-foreground text-xs'>
                          {t(
                            'Use an empty group to follow the user group, "auto" for automatic routing, or a specific group name.'
                          )}
                        </p>
                      </>
                    ) : (
                      <InitialTokenRules
                        rules={config.rules}
                        groups={props.groups}
                        maximum={maximum}
                        onChange={(rules) =>
                          field.onChange(
                            JSON.stringify({ ...config, rules }, null, 2)
                          )
                        }
                      />
                    )}
                  </>
                )}
                {error && (
                  <p role='alert' className='text-destructive text-sm'>
                    {error}
                  </p>
                )}
              </SettingsControlGroup>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
