import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { CheckCircle2, Clock, Loader2, Play } from 'lucide-react'
import { jobApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'

interface DoneStepProps {
  onFinish: () => void
  done: boolean
  missing: string[]
}

const DoneStep = ({ onFinish, done, missing }: DoneStepProps) => {
  const navigate = useNavigate()
  const { currentOrg } = useAuthStore()
  const { addToast } = useUIStore()
  const [isRunning, setIsRunning] = useState(false)

  // "a storage target, a registered agent and a backup job"
  const missingList = missing.length > 1
    ? `${missing.slice(0, -1).join(', ')} and ${missing[missing.length - 1]}`
    : missing[0]

  const handleRunFirstBackup = async () => {
    if (!currentOrg) return
    setIsRunning(true)
    try {
      const jobs = await jobApi.list(currentOrg.id, { limit: 1 })
      const firstJob = jobs.data[0]
      if (!firstJob) {
        navigate('/jobs')
        return
      }
      await jobApi.runNow(currentOrg.id, firstJob.id)
      addToast('success', `Started "${firstJob.name}"`)
      navigate(`/jobs/${firstJob.id}`)
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to start backup job')
    } finally {
      setIsRunning(false)
    }
  }

  return (
    <div className="w-full max-w-xl mx-auto flex flex-col items-center gap-6 text-center">
      <div className={`w-16 h-16 rounded-2xl flex items-center justify-center ${done ? 'bg-primary-container text-primary' : 'bg-surface-container-high text-on-surface-variant'}`}>
        {done ? <CheckCircle2 size={30} /> : <Clock size={30} />}
      </div>
      {done ? (
        <div>
          <h2 className="text-[24px] font-semibold text-on-surface">You're all set</h2>
          <p className="text-[14px] text-on-surface-variant mt-2">
            Your storage, agent and first backup job are ready. Run it now to verify everything
            end-to-end, or head straight to the dashboard.
          </p>
        </div>
      ) : (
        <div>
          <h2 className="text-[24px] font-semibold text-on-surface">Finish setup anytime</h2>
          <p className="text-[14px] text-on-surface-variant mt-2">
            Your setup is saved. Backups start once you have {missingList}. The dashboard checklist
            picks up right where you left off.
          </p>
        </div>
      )}
      <div className="flex flex-wrap items-center justify-center gap-3">
        {done && (
          <button
            type="button"
            disabled={isRunning}
            onClick={() => void handleRunFirstBackup()}
            className="flex items-center gap-2 px-5 h-10 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary-container transition-colors disabled:opacity-60"
          >
            {isRunning ? <Loader2 size={15} className="animate-spin" /> : <Play size={15} />}
            {isRunning ? 'Starting…' : 'Run first backup now'}
          </button>
        )}
        <button
          type="button"
          onClick={onFinish}
          className={
            done
              ? 'px-5 h-10 rounded-lg border border-surface-variant text-on-surface text-[13px] font-medium hover:bg-surface-container-low transition-colors'
              : 'px-5 h-10 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary-container transition-colors'
          }
        >
          Go to dashboard
        </button>
      </div>
    </div>
  )
}

export default DoneStep
