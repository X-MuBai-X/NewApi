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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'

import { updateAdminTask } from '../api'
import type { AdminTaskDefinition, AdminTaskTier } from '../types'

interface TaskCatalogEditorProps {
  tasks: AdminTaskDefinition[]
  loading?: boolean
  onChanged: () => void
}

const METRICS = [
  'checkin',
  'call_count',
  'stream_count',
  'model_diversity',
  'hour_bucket',
  'prompt_tokens',
  'full_attendance',
  'profile_complete',
  'invite_charge',
]

function metricLabel(t: (key: string) => string, metric: string): string {
  switch (metric) {
    case 'checkin':
      return t('Check in')
    case 'call_count':
      return t('Call count')
    case 'stream_count':
      return t('Stream count')
    case 'model_diversity':
      return t('Model diversity')
    case 'hour_bucket':
      return t('Hour bucket')
    case 'prompt_tokens':
      return t('Prompt tokens')
    case 'full_attendance':
      return t('Full attendance')
    case 'profile_complete':
      return t('Profile complete')
    case 'invite_charge':
      return t('Invite first recharge')
    default:
      return metric
  }
}

type EditableTier = {
  metric: string
  threshold: string
  threshold2: string
  amount: string
  amountCycle: string
  useMultiplier: boolean
}

function toEditable(tiers: AdminTaskTier[]): EditableTier[] {
  return tiers.map((tier) => ({
    metric: tier.metric,
    threshold: String(tier.threshold ?? 0),
    threshold2: String(tier.threshold2 ?? 0),
    amount: String(tier.amount ?? 0),
    amountCycle: (tier.amount_cycle ?? []).join(', '),
    useMultiplier: tier.use_multiplier,
  }))
}

function parseCycle(raw: string): number[] {
  if (!raw.trim()) return []
  return raw
    .split(',')
    .map((item) => Number(item.trim()))
    .filter((value) => Number.isFinite(value))
}

export function TaskCatalogEditor(props: TaskCatalogEditorProps) {
  const { t } = useTranslation()
  const [editingId, setEditingId] = useState<string | null>(null)
  const [draft, setDraft] = useState<{
    name: string
    description: string
    enabled: boolean
    includeInFull: boolean
    sort: string
    maxCount: string
    tiers: EditableTier[]
  } | null>(null)
  const [saving, setSaving] = useState(false)

  const editing = useMemo(
    () => props.tasks.find((task) => task.task_id === editingId) ?? null,
    [props.tasks, editingId]
  )

  const startEdit = (task: AdminTaskDefinition) => {
    setEditingId(task.task_id)
    setDraft({
      name: task.name,
      description: task.description,
      enabled: task.enabled,
      includeInFull: task.include_in_full,
      sort: String(task.sort ?? 0),
      maxCount: String(task.max_count ?? 1),
      tiers: toEditable(task.tiers),
    })
  }

  const updateTier = (
    index: number,
    patch: Partial<EditableTier>
  ) => {
    setDraft((current) => {
      if (!current) return current
      const tiers = current.tiers.map((tier, i) =>
        i === index ? { ...tier, ...patch } : tier
      )
      return { ...current, tiers }
    })
  }

  const save = async () => {
    if (!editing || !draft) return
    setSaving(true)
    try {
      const response = await updateAdminTask(editing.task_id, {
        name: draft.name,
        description: draft.description,
        cycle_type: editing.cycle_type,
        max_count: Number(draft.maxCount) || 1,
        include_in_full: draft.includeInFull,
        enabled: draft.enabled,
        sort: Number(draft.sort) || 0,
        tiers: draft.tiers.map((tier) => ({
          metric: tier.metric,
          threshold: Number(tier.threshold) || 0,
          threshold2: Number(tier.threshold2) || 0,
          amount: Number(tier.amount) || 0,
          amount_cycle: parseCycle(tier.amountCycle),
          use_multiplier: tier.useMultiplier,
        })),
      })
      if (!response.success) {
        toast.error(response.message || t('Save failed'))
        return
      }
      toast.success(t('Task updated'))
      setEditingId(null)
      setDraft(null)
      props.onChanged()
    } catch (error) {
      toast.error(error instanceof Error ? error.message : t('Save failed'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card size='sm' className='gap-3'>
      <CardHeader className='gap-1'>
        <CardTitle className='text-base'>{t('Task Catalog')}</CardTitle>
        <CardDescription>
          {t(
            'Saving a tier runs the anti-printing check: the reward must stay below the consumption the behaviour itself causes.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='flex flex-col gap-2'>
        {props.loading && props.tasks.length === 0 ? (
          <div className='text-muted-foreground py-4 text-center text-sm'>
            {t('Loading...')}
          </div>
        ) : (
          props.tasks.map((task) => (
            <div key={task.task_id} className='rounded-lg border'>
              <div className='flex flex-wrap items-center gap-3 px-3 py-2 text-sm'>
                <div className='min-w-0 flex-1'>
                  <div className='flex items-center gap-2'>
                    <span className='truncate font-medium'>{task.name}</span>
                    <span className='text-muted-foreground font-mono text-xs'>
                      {task.task_id}
                    </span>
                  </div>
                  <div className='text-muted-foreground truncate text-xs'>
                    {task.description}
                  </div>
                </div>
                <Badge variant='outline'>{task.cycle_type}</Badge>
                {task.include_in_full && (
                  <Badge variant='outline'>{t('Counts for full attendance')}</Badge>
                )}
                <Badge variant={task.enabled ? 'default' : 'secondary'}>
                  {task.enabled ? t('Enabled') : t('Disabled')}
                </Badge>
                <span className='text-muted-foreground font-mono text-xs'>
                  v{task.version}
                </span>
                <Button
                  size='sm'
                  variant='outline'
                  onClick={() =>
                    editingId === task.task_id
                      ? setEditingId(null)
                      : startEdit(task)
                  }
                >
                  {editingId === task.task_id ? t('Cancel') : t('Edit')}
                </Button>
              </div>

              {editingId === task.task_id && draft && (
                <div className='flex flex-col gap-3 border-t px-3 py-3'>
                  <div className='grid gap-3 md:grid-cols-2'>
                    <label className='flex flex-col gap-1 text-sm'>
                      <span className='text-muted-foreground text-xs'>{t('Name')}</span>
                      <Input
                        value={draft.name}
                        onChange={(event) =>
                          setDraft({ ...draft, name: event.target.value })
                        }
                      />
                    </label>
                    <label className='flex flex-col gap-1 text-sm'>
                      <span className='text-muted-foreground text-xs'>
                        {t('Description')}
                      </span>
                      <Input
                        value={draft.description}
                        onChange={(event) =>
                          setDraft({ ...draft, description: event.target.value })
                        }
                      />
                    </label>
                    <label className='flex flex-col gap-1 text-sm'>
                      <span className='text-muted-foreground text-xs'>{t('Sort')}</span>
                      <Input
                        type='number'
                        value={draft.sort}
                        onChange={(event) =>
                          setDraft({ ...draft, sort: event.target.value })
                        }
                      />
                    </label>
                    <label className='flex flex-col gap-1 text-sm'>
                      <span className='text-muted-foreground text-xs'>
                        {t('Max count')}
                      </span>
                      <Input
                        type='number'
                        value={draft.maxCount}
                        onChange={(event) =>
                          setDraft({ ...draft, maxCount: event.target.value })
                        }
                      />
                    </label>
                  </div>

                  <div className='flex flex-wrap items-center gap-6'>
                    <label className='flex items-center gap-2 text-sm'>
                      <Switch
                        checked={draft.enabled}
                        onCheckedChange={(checked) =>
                          setDraft({ ...draft, enabled: checked })
                        }
                      />
                      {t('Enabled')}
                    </label>
                    <label className='flex items-center gap-2 text-sm'>
                      <Switch
                        checked={draft.includeInFull}
                        onCheckedChange={(checked) =>
                          setDraft({ ...draft, includeInFull: checked })
                        }
                      />
                      {t('Counts for full attendance')}
                    </label>
                  </div>

                  <div className='flex flex-col gap-2'>
                    <div className='text-sm font-medium'>{t('Tiers')}</div>
                    {draft.tiers.map((tier, index) => (
                      <div
                        key={index}
                        className='grid gap-2 rounded-md border px-2 py-2 md:grid-cols-6'
                      >
                        <label className='flex flex-col gap-1 text-xs'>
                          <span className='text-muted-foreground'>{t('Metric')}</span>
                          <NativeSelect
                            value={tier.metric}
                            onChange={(event) =>
                              updateTier(index, { metric: event.target.value })
                            }
                          >
                            {METRICS.map((metric) => (
                              <NativeSelectOption key={metric} value={metric}>
                                {metricLabel(t, metric)}
                              </NativeSelectOption>
                            ))}
                          </NativeSelect>
                        </label>
                        <label className='flex flex-col gap-1 text-xs'>
                          <span className='text-muted-foreground'>
                            {t('Threshold')}
                          </span>
                          <Input
                            type='number'
                            value={tier.threshold}
                            onChange={(event) =>
                              updateTier(index, { threshold: event.target.value })
                            }
                          />
                        </label>
                        <label className='flex flex-col gap-1 text-xs'>
                          <span className='text-muted-foreground'>
                            {t('Threshold 2')}
                          </span>
                          <Input
                            type='number'
                            value={tier.threshold2}
                            onChange={(event) =>
                              updateTier(index, { threshold2: event.target.value })
                            }
                          />
                        </label>
                        <label className='flex flex-col gap-1 text-xs'>
                          <span className='text-muted-foreground'>{t('Amount')}</span>
                          <Input
                            type='number'
                            value={tier.amount}
                            onChange={(event) =>
                              updateTier(index, { amount: event.target.value })
                            }
                          />
                        </label>
                        <label className='flex flex-col gap-1 text-xs'>
                          <span className='text-muted-foreground'>
                            {t('Amount cycle')}
                          </span>
                          <Input
                            value={tier.amountCycle}
                            placeholder='1200, 1300, ...'
                            onChange={(event) =>
                              updateTier(index, { amountCycle: event.target.value })
                            }
                          />
                        </label>
                        <label className='flex items-center gap-2 self-end text-xs'>
                          <Switch
                            checked={tier.useMultiplier}
                            onCheckedChange={(checked) =>
                              updateTier(index, { useMultiplier: checked })
                            }
                          />
                          {t('Bonus applies')}
                        </label>
                      </div>
                    ))}
                  </div>

                  <div className='flex items-center gap-2'>
                    <Button size='sm' onClick={() => void save()} disabled={saving}>
                      {saving ? t('Saving...') : t('Save')}
                    </Button>
                    <Button
                      size='sm'
                      variant='ghost'
                      onClick={() => {
                        setEditingId(null)
                        setDraft(null)
                      }}
                    >
                      {t('Cancel')}
                    </Button>
                  </div>
                </div>
              )}
            </div>
          ))
        )}
      </CardContent>
    </Card>
  )
}
