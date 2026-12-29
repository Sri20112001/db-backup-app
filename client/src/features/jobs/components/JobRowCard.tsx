import { Archive, Clock, Cloud, History, MoreVertical, Pencil, Play } from 'lucide-react'
import StatusBadge from '@/components/StatusBadge'
import {
  DbfIcon,
  FileSystemIcon,
  MongoDbIcon,
  MssqlServerIcon,
  PostgresIcon,
} from '@/components/ui/SourceIcons'
import { typeLabel } from '@/components/ui/typeLabel'
import { describeSchedule } from '@/utils/schedule'
import type { BackupJob } from '@/types'

const SOURCE_ICON = {
  FILESYSTEM: FileSystemIcon,
  MSSQL_SERVER: MssqlServerIcon,
  POSTGRES: PostgresIcon,
  MONGODB: MongoDbIcon,
  DBF: DbfIcon,
}

interface JobRowCardProps {
  job: BackupJob
  isStarting: boolean
  onOpen: (jobId: string) => void
  onRunNow: (job: BackupJob) => void
  onToggle: (job: BackupJob) => void
  onEdit: (jobId: string) => void
  canOperate: boolean
  canAdmin: boolean
}

export default function JobRowCard({
  job,
  isStarting,
  onOpen,
  onRunNow,
  onToggle,
  onEdit,
  canOperate,
  canAdmin,
}: JobRowCardProps) {
  const schedule = job.schedule ? describeSchedule(job.schedule.cron_expr, job.schedule.timezone) : 'No schedule'
  const SourceIcon = SOURCE_ICON[job.source_type] ?? Archive

  return (
    <div
      role="button"
      tabIndex={0}
      onClick={() => onOpen(job.id)}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault()
          onOpen(job.id)
        }
      }}
      className="group relative flex flex-col xl:grid xl:grid-cols-12 gap-3 xl:gap-4 items-stretch xl:items-center p-4 rounded-xl bg-surface-container-lowest shadow-sm hover:border-outline transition-colors cursor-pointer border border-surface-variant focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary"
    >
      {/* Workload & Source */}
      <div className="xl:col-span-4 flex items-start gap-3 min-w-0">
        <div
          className={`w-10 h-10 rounded-lg flex items-center justify-center shrink-0 mt-0.5 ${
            job.enabled
              ? 'bg-primary-container/40 text-on-primary-container'
              : 'bg-surface-variant text-on-surface-variant'
          }`}
        >
          <SourceIcon size={20} />
        </div>
        <div className="flex flex-col min-w-0">
          <div className="flex items-center gap-2 flex-wrap">
            <span className="text-[14px] font-semibold text-on-surface truncate">{job.name}</span>
            <span className="px-2 py-0.5 rounded bg-surface-container-high text-on-surface-variant text-[11px] font-medium">
              {typeLabel(job.source_type)}
            </span>
            {job.encrypted && (
              <span className="px-1.5 py-0.5 rounded bg-surface-container-high text-on-surface-variant text-[11px] font-medium">
                AES-256
              </span>
            )}
          </div>
          <p className="font-mono text-[11px] text-on-surface-variant mt-0.5 truncate">
            {job.source_path || job.source_database || '—'}
          </p>
        </div>
      </div>

      {/* Agent & storage */}
      <div className="xl:col-span-2 flex flex-col gap-1 min-w-0">
        <div className="flex items-center gap-1.5 font-mono text-[12px] text-on-surface">
          <span
            className={`w-2 h-2 rounded-full shrink-0 ${
              job.agent?.status === 'ONLINE' ? 'bg-success' : 'bg-inactive'
            }`}
          />
          <span className="font-medium truncate">{job.agent?.name ?? '—'}</span>
        </div>
        <div className="flex items-center gap-1 text-on-surface-variant text-[11px] truncate">
          <Cloud size={12} className="shrink-0" />
          <span className="truncate">{job.storage_target?.name ?? '—'}</span>
        </div>
      </div>

      {/* Schedule */}
      <div className="xl:col-span-2 flex flex-col gap-1 min-w-0">
        <div className="flex items-center gap-1.5 text-[13px] text-on-surface">
          <Clock size={14} className="text-on-surface-variant shrink-0" />
          <span className="truncate" title={schedule}>{schedule.replace(/ \([^)]*\)$/, '')}</span>
        </div>
        <div className="flex items-center gap-1.5 text-[11px] text-on-surface-variant">
          <History size={12} className="shrink-0" />
          <span>{job.retention_days}d retention</span>
        </div>
      </div>

      {/* Status */}
      <div className="xl:col-span-2 flex flex-col gap-1">
        <StatusBadge status={job.enabled ? 'ENABLED' : 'DISABLED'} size="sm" />
        <span className="text-[11px] text-on-surface-variant">
          {job.mode === 'COMPRESSED' ? 'Compressed' : 'Not compressed'}
        </span>
      </div>

      {/* Actions */}
      <div
        className="xl:col-span-2 flex items-center justify-end gap-2 shrink-0 pt-2 xl:pt-0 border-t border-surface-variant xl:border-none"
        onClick={(e) => e.stopPropagation()}
      >
        {canOperate && (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation()
              onRunNow(job)
            }}
            disabled={isStarting}
            className="inline-flex items-center gap-1.5 px-2.5 h-8 rounded-lg bg-primary/10 text-primary text-[12px] font-medium whitespace-nowrap hover:bg-primary hover:text-on-primary transition-colors disabled:opacity-50"
          >
            <Play size={14} />
            {isStarting ? 'Starting…' : 'Run Now'}
          </button>
        )}

        {canAdmin && (
          <label
            className="relative inline-flex items-center cursor-pointer"
            title={job.enabled ? 'Disable' : 'Enable'}
          >
            <input
              type="checkbox"
              checked={job.enabled}
              onChange={() => onToggle(job)}
              className="sr-only peer"
            />
            <div className="w-9 h-5 bg-surface-variant peer-focus:outline-none rounded-full peer peer-checked:after:translate-x-full peer-checked:after:border-white after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:bg-surface-container-lowest after:rounded-full after:h-4 after:w-4 after:transition-all peer-checked:bg-primary" />
          </label>
        )}

        {canOperate && (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation()
              onEdit(job.id)
            }}
            title="Edit job"
            className="p-1.5 rounded-lg text-on-surface-variant hover:text-on-surface hover:bg-surface-container-high transition-colors"
          >
            <Pencil size={16} />
          </button>
        )}

        <button
          type="button"
          onClick={(e) => {
            e.stopPropagation()
            onOpen(job.id)
          }}
          title="View details"
          className="p-1.5 rounded-lg text-on-surface-variant hover:text-on-surface hover:bg-surface-container-high transition-colors"
        >
          <MoreVertical size={18} />
        </button>
      </div>
    </div>
  )
}
