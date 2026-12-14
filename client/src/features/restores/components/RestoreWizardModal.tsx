import type { Dispatch, SetStateAction } from 'react'
import { AlertTriangle, ArrowLeft, ArrowRight, Check, Loader2 } from 'lucide-react'
import Modal from '@/components/ui/modal/Modal'
import StatusBadge from '@/components/StatusBadge'
import { formatRelative } from '@/utils/format'
import type { Agent, BackupRun, DatabaseConnection } from '@/types'
import type { RestoreFormState } from '../hooks/useRestores'

interface RestoreWizardModalProps {
  onClose: () => void
  wizardStep: number
  setWizardStep: Dispatch<SetStateAction<number>>
  recentRuns: BackupRun[]
  agents: Agent[]
  form: RestoreFormState
  setForm: Dispatch<SetStateAction<RestoreFormState>>
  isSubmitting: boolean
  selectedRun?: BackupRun
  selectedConnection?: DatabaseConnection
  onSelectRun: (run: BackupRun) => void
  onSubmit: () => void
}

const WIZARD_STEPS = ['Recovery Point', 'Destination', 'Confirm']

const inputCls =
  'w-full h-9 px-3 rounded-lg border border-surface-variant bg-surface-container-low text-[14px] text-on-surface focus:outline-none focus:ring-2 focus:ring-primary/20 focus:border-primary transition-all'

export default function RestoreWizardModal({
  onClose,
  wizardStep,
  setWizardStep,
  recentRuns,
  agents,
  form,
  setForm,
  isSubmitting,
  selectedRun,
  selectedConnection,
  onSelectRun,
  onSubmit,
}: RestoreWizardModalProps) {
  const isDbSource =
    selectedRun?.backup_job?.source_type === 'MSSQL_SERVER' ||
    selectedRun?.backup_job?.source_type === 'POSTGRES' ||
    selectedRun?.backup_job?.source_type === 'MONGODB'

  return (
    <Modal isOpen onClose={onClose} title="New Restore" size="lg">
      <div className="flex flex-col gap-5">
        {/* Step indicator */}
        <div className="flex items-center gap-1 pb-3 border-b border-surface-variant">
          {WIZARD_STEPS.map((s, i) => (
            <div key={s} className="flex items-center flex-1">
              <div className="flex flex-col items-center flex-1">
                <div
                  className={`w-7 h-7 rounded-full flex items-center justify-center text-[12px] font-semibold ${
                    i <= wizardStep
                      ? 'bg-primary text-on-primary'
                      : 'bg-surface-container-high text-on-surface-variant'
                  }`}
                >
                  {i < wizardStep ? <Check size={14} /> : i + 1}
                </div>
                <span className="text-[10px] text-on-surface-variant mt-1 text-center">{s}</span>
              </div>
              {i < 2 && (
                <div className={`h-0.5 flex-1 mx-1 mb-4 ${i < wizardStep ? 'bg-primary' : 'bg-surface-container-high'}`} />
              )}
            </div>
          ))}
        </div>

        {/* Step body */}
        <div className="flex flex-col gap-4">
          {wizardStep === 0 && (
            <>
              <h3 className="text-[14px] font-semibold text-on-surface">Select Recovery Point</h3>
              <p className="text-[12px] text-on-surface-variant -mt-2">
                Only successfully completed backups are listed — failed or partial runs can never be restored.
              </p>
              <div className="flex flex-col gap-2 max-h-80 overflow-y-auto pr-0.5">
                {recentRuns.map((run) => (
                  <button
                    key={run.id}
                    type="button"
                    onClick={() => onSelectRun(run)}
                    className={`flex items-center gap-3 p-3.5 rounded-xl border-2 text-left transition-all ${
                      form.backup_run_id === run.id
                        ? 'border-primary bg-primary-container/20'
                        : 'border-surface-variant hover:border-outline'
                    }`}
                  >
                    <div className="flex-1 min-w-0">
                      <p className="text-[13px] font-semibold text-on-surface">{run.backup_job?.name ?? '—'}</p>
                      <p className="text-[11px] text-on-surface-variant">
                        {formatRelative(run.completed_at)} · {run.backup_job?.source_type}
                      </p>
                    </div>
                    <StatusBadge status={run.status} size="sm" />
                  </button>
                ))}
              </div>
            </>
          )}

          {wizardStep === 1 && (
            <>
              <h3 className="text-[14px] font-semibold text-on-surface">Destination</h3>
              {selectedConnection && (
                <div className="p-3 rounded-lg bg-primary-container/20 border border-primary/30 text-[12px] text-on-surface">
                  Restores using saved connection <span className="font-semibold">{selectedConnection.name}</span> (
                  {selectedConnection.host}:{selectedConnection.port}) — agent is pinned to the connection's agent and
                  credentials resolve securely.
                </div>
              )}
              <div>
                <label className="block text-[13px] font-medium text-on-surface-variant mb-1.5">
                  Target Agent{selectedConnection ? ' (pinned to connection)' : ''}
                </label>
                <select
                  value={form.agent_id}
                  onChange={(e) => setForm((f) => ({ ...f, agent_id: e.target.value }))}
                  disabled={!!selectedConnection}
                  className={`${inputCls} ${selectedConnection ? 'opacity-60' : ''}`}
                >
                  <option value="">Select agent...</option>
                  {agents.map((a) => (
                    <option key={a.id} value={a.id}>
                      {a.name} ({a.status})
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label className="block text-[13px] font-medium text-on-surface-variant mb-1.5">
                  Destination Path (leave empty for original)
                </label>
                <input
                  type="text"
                  value={form.destination_path}
                  onChange={(e) => setForm((f) => ({ ...f, destination_path: e.target.value }))}
                  placeholder="D:\Restored\"
                  className={`${inputCls} font-mono text-[13px]`}
                />
              </div>
              {isDbSource && (
                <div>
                  <label className="block text-[13px] font-medium text-on-surface-variant mb-1.5">
                    Target Database Name
                  </label>
                  <input
                    type="text"
                    value={form.target_database}
                    onChange={(e) => setForm((f) => ({ ...f, target_database: e.target.value }))}
                    placeholder="ERP_Restored"
                    className={`${inputCls} font-mono text-[13px]`}
                  />
                </div>
              )}
            </>
          )}

          {wizardStep === 2 && (
            <>
              <h3 className="text-[14px] font-semibold text-on-surface">Confirm Restore</h3>
              <div className="flex flex-col gap-2 text-[13px]">
                {[
                  { label: 'Recovery Point', value: selectedRun?.backup_job?.name ?? '—' },
                  { label: 'Agent', value: agents.find((a) => a.id === form.agent_id)?.name ?? '—' },
                  { label: 'Destination', value: form.destination_path || 'Original location' },
                  ...(form.target_database ? [{ label: 'Target DB', value: form.target_database }] : []),
                ].map((r) => (
                  <div key={r.label} className="flex items-start gap-3">
                    <span className="text-on-surface-variant w-32 shrink-0">{r.label}</span>
                    <span className="text-on-surface font-medium">{r.value}</span>
                  </div>
                ))}
              </div>
              <div className="flex items-center gap-2 p-3 rounded-lg bg-error-container/40 border border-error text-on-error-container text-[12px]">
                <AlertTriangle size={15} className="shrink-0 text-error" />
                <span>This will overwrite existing data at the destination path.</span>
              </div>
            </>
          )}
        </div>

        {/* Footer actions */}
        <div className="flex items-center justify-between pt-3 border-t border-surface-variant">
          <button
            type="button"
            onClick={() => (wizardStep === 0 ? onClose() : setWizardStep((s) => s - 1))}
            className="inline-flex items-center gap-1.5 px-4 h-9 rounded-lg bg-surface-container-lowest border border-surface-variant text-on-surface text-[13px] font-medium hover:bg-surface-container-low transition-colors"
          >
            {wizardStep > 0 && <ArrowLeft size={14} />}
            {wizardStep === 0 ? 'Cancel' : 'Back'}
          </button>
          {wizardStep < 2 ? (
            <button
              type="button"
              onClick={() => setWizardStep((s) => s + 1)}
              disabled={wizardStep === 0 ? !form.backup_run_id : !form.agent_id}
              className="inline-flex items-center gap-1.5 px-4 h-9 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary-container transition-colors disabled:opacity-50"
            >
              Next
              <ArrowRight size={14} />
            </button>
          ) : (
            <button
              type="button"
              onClick={onSubmit}
              disabled={isSubmitting}
              className="px-4 h-9 rounded-lg bg-error text-on-primary text-[13px] font-medium hover:bg-error transition-colors disabled:opacity-60 inline-flex items-center gap-2"
            >
              {isSubmitting && <Loader2 size={14} className="animate-spin" />}
              Start Restore
            </button>
          )}
        </div>
      </div>
    </Modal>
  )
}
