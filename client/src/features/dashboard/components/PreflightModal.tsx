import { AlertTriangle, CheckCircle2, XCircle } from 'lucide-react'
import Modal from '@/components/ui/modal/Modal'
import type { PreflightResult } from '@/types'

interface PreflightModalProps {
  result: PreflightResult
  onClose: () => void
  onRunAnyway: () => void
}

const PreflightModal = ({ result, onClose, onRunAnyway }: PreflightModalProps) => {
  return (
    <Modal isOpen onClose={onClose} title="Pre-flight Checks" size="md">
      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-2">
          {result.checks.map((ch, i) => (
            <div
              key={`${i}-${ch.name}`}
              className="flex items-start gap-3 p-2.5 rounded-lg bg-surface-container-low"
            >
              <span className="mt-0.5 shrink-0">
                {ch.status === 'OK' ? (
                  <CheckCircle2 size={16} className="text-success" />
                ) : ch.status === 'WARN' ? (
                  <AlertTriangle size={16} className="text-warning" />
                ) : (
                  <XCircle size={16} className="text-error" />
                )}
              </span>
              <div>
                <p className="text-[13px] font-medium text-on-surface">{ch.name}</p>
                {ch.detail && <p className="text-[12px] text-on-surface-variant mt-0.5">{ch.detail}</p>}
              </div>
            </div>
          ))}
        </div>
        {result.overall === 'FAIL' ? (
          <p className="text-[13px] text-error font-medium">Fix the issues above before running this backup.</p>
        ) : (
          <div className="flex gap-3 justify-end pt-2">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2 rounded-lg text-[13px] text-on-surface-variant hover:bg-surface-container-high"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={onRunAnyway}
              className="px-4 py-2 rounded-lg bg-warning text-on-warning text-[13px] font-medium hover:opacity-90"
            >
              Run anyway
            </button>
          </div>
        )}
      </div>
    </Modal>
  )
}

export default PreflightModal
