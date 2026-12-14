import { useState } from 'react'
import { ArrowLeft } from 'lucide-react'
import { storageApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import StorageTargetForm from '@/features/storage/components/StorageTargetForm'
import StepShell from '../components/StepShell'

interface StorageStepProps {
  onDone: () => void
  onBack: () => void
  onSkip?: () => void
}

const StorageStep = ({ onDone, onBack, onSkip }: StorageStepProps) => {
  const { currentOrg } = useAuthStore()
  const { addToast } = useUIStore()
  const [isSubmitting, setIsSubmitting] = useState(false)

  const handleSubmit = async (data: Record<string, unknown>) => {
    if (!currentOrg) return
    setIsSubmitting(true)
    try {
      await storageApi.create(currentOrg.id, data)
      addToast('success', 'Storage target added')
      onDone()
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to add storage target')
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <StepShell title="Add a storage target" subtitle="Backups need somewhere to go. Configure an S3-compatible bucket or a local path.">
      <StorageTargetForm onSubmit={handleSubmit} isSubmitting={isSubmitting} submitLabel="Save & continue" />
      <div className="flex items-center justify-between">
        <button type="button" onClick={onBack} className="inline-flex items-center gap-1 text-[13px] text-on-surface-variant hover:text-on-surface transition-colors">
          <ArrowLeft size={14} />
          Back
        </button>
        {onSkip && (
          <button type="button" onClick={onSkip} className="text-[13px] text-on-surface-variant hover:text-on-surface transition-colors">
            Skip for now
          </button>
        )}
      </div>
    </StepShell>
  )
}

export default StorageStep
