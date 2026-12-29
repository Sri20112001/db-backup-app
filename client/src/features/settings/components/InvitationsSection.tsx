import { useCallback, useMemo, useState } from 'react'
import { Copy, Loader2, UserPlus, X } from 'lucide-react'
import { memberApi } from '@/services/api'
import { useUIStore } from '@/store/uiStore'
import { useOptimisticQuery } from '@/hooks/useOptimisticQuery'
import { INVITE_URL } from '@/CONSTANTS'
import type { Invitation, MemberRole } from '@/types'

const NO_INVITATIONS: Invitation[] = []

interface Props {
  orgId: string
  roles: MemberRole[]
}

/** Invite button, the invite dialog, and the invitations nobody accepted yet. */
const InvitationsSection = ({ orgId, roles }: Props) => {
  const { addToast } = useUIStore()
  const fetchInvitations = useMemo(() => () => memberApi.invitations(orgId), [orgId])
  const onLoadError = useCallback(() => addToast('error', 'Failed to load invitations'), [addToast])
  const { value: invitations, reload, mutate } = useOptimisticQuery(NO_INVITATIONS, fetchInvitations, onLoadError)
  const [isOpen, setIsOpen] = useState(false)
  const [form, setForm] = useState({ email: '', role: 'VIEWER' as MemberRole })
  const [isSending, setIsSending] = useState(false)
  const [link, setLink] = useState('')

  const close = () => {
    setIsOpen(false)
    setLink('')
    setForm({ email: '', role: 'VIEWER' })
  }

  const handleInvite = async (e: React.FormEvent) => {
    e.preventDefault()
    setIsSending(true)
    try {
      const created = await memberApi.invite(orgId, form.email.trim(), form.role)
      if (created.emailed) addToast('success', `Invitation sent to ${created.email}`)
      if (created.token) setLink(`${INVITE_URL}#${created.token}`)
      else close()
      reload()
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to invite')
    } finally {
      setIsSending(false)
    }
  }

  const handleRevoke = async (invitation: Invitation) => {
    try {
      await mutate({
        keys: [invitation.id],
        patch: (list) => list.filter((i) => i.id !== invitation.id),
        request: () => memberApi.revokeInvitation(orgId, invitation.id),
      })
      addToast('success', 'Invitation cancelled')
    } catch (err: unknown) {
      addToast('error', err instanceof Error ? err.message : 'Failed to cancel the invitation')
    }
  }

  const handleCopy = async () => {
    try {
      await navigator.clipboard.writeText(link)
      addToast('success', 'Link copied')
    } catch {
      addToast('error', 'Could not copy. Select the link and copy it yourself.')
    }
  }

  const inputCls = 'w-full h-9 px-3 rounded-lg border border-surface-variant bg-surface-container-low text-[14px] text-on-surface focus:outline-none focus:ring-2 focus:ring-primary/20 focus:border-primary transition-all'
  const labelCls = 'block text-[13px] font-medium text-on-surface-variant mb-1.5'

  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center justify-between">
        <h2 className="text-[14px] font-semibold text-on-surface">Pending Invitations ({invitations.length})</h2>
        <button type="button" onClick={() => setIsOpen(true)} className="flex items-center gap-1.5 px-3 h-8 rounded-lg bg-primary text-on-primary text-[12px] font-medium hover:bg-primary/90 transition-colors">
          <UserPlus size={14} />
          Invite Member
        </button>
      </div>

      {invitations.length > 0 && (
        <ul className="flex flex-col divide-y divide-surface-variant rounded-xl bg-surface-container-lowest border border-surface-variant shadow-sm max-h-[240px] overflow-y-auto">
          {invitations.map((i) => (
            <li key={i.id} className="flex items-center gap-3 px-4 py-2.5 text-[13px]">
              <span className="flex-1 min-w-0 truncate text-on-surface">{i.email}</span>
              <span className="text-[11px] font-semibold uppercase text-on-surface-variant">{i.role}</span>
              <span className="hidden sm:inline text-on-surface-variant">Expires {new Date(i.expires_at).toLocaleDateString()}</span>
              <button type="button" onClick={() => void handleRevoke(i)} title="Cancel invitation" aria-label={`Cancel invitation for ${i.email}`} className="p-1 rounded text-on-surface-variant hover:text-error hover:bg-error-container/30 transition-colors">
                <X size={14} />
              </button>
            </li>
          ))}
        </ul>
      )}

      {isOpen && (
        <div className="fixed inset-0 z-[200] flex items-center justify-center">
          <div className="absolute inset-0 bg-on-surface/30 backdrop-blur-[2px]" onClick={close} />
          <div role="dialog" aria-modal="true" aria-label="Invite member" className="relative bg-surface-container-lowest rounded-xl shadow-2xl p-6 w-full max-w-md mx-4 border border-surface-variant">
            <h2 className="text-[16px] font-semibold text-on-surface mb-4">Invite Member</h2>
            {link ? (
              <div className="flex flex-col gap-4">
                <p className="text-[13px] text-on-surface-variant">
                  Send this link to {form.email}. It works once, expires in 7 days, and is not shown again.
                </p>
                <div className="flex items-center gap-2">
                  <input type="text" readOnly value={link} aria-label="Invitation link" onFocus={(e) => e.target.select()} className={`${inputCls} font-mono text-[12px]`} />
                  <button type="button" onClick={() => void handleCopy()} title="Copy link" aria-label="Copy link" className="h-9 px-3 rounded-lg bg-primary text-on-primary hover:bg-primary/90 transition-colors">
                    <Copy size={14} />
                  </button>
                </div>
                <button type="button" onClick={close} className="self-end px-4 h-9 rounded-lg border border-surface-variant text-on-surface text-[13px] font-medium hover:bg-surface-container-low transition-colors">Done</button>
              </div>
            ) : (
              <form onSubmit={handleInvite} className="flex flex-col gap-4">
                <div>
                  <label className={labelCls} htmlFor="invite-to">Username or Email *</label>
                  <input id="invite-to" type="text" value={form.email} onChange={(e) => setForm((f) => ({ ...f, email: e.target.value }))} required className={inputCls} />
                </div>
                <div>
                  <label className={labelCls} htmlFor="invite-role">Role *</label>
                  <select id="invite-role" value={form.role} onChange={(e) => setForm((f) => ({ ...f, role: e.target.value as MemberRole }))} className={inputCls}>
                    {roles.map((r) => <option key={r} value={r}>{r}</option>)}
                  </select>
                </div>
                <p className="text-[12px] text-on-surface-variant">They choose their own password when they accept.</p>
                <div className="flex items-center justify-end gap-3 mt-2">
                  <button type="button" onClick={close} className="px-4 h-9 rounded-lg bg-surface-container-lowest border border-surface-variant text-on-surface text-[13px] font-medium hover:bg-surface-container-low transition-colors">Cancel</button>
                  <button type="submit" disabled={isSending} className="px-4 h-9 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary/90 transition-colors disabled:opacity-60 flex items-center gap-2">
                    {isSending && <Loader2 size={14} className="animate-spin" />}
                    Invite
                  </button>
                </div>
              </form>
            )}
          </div>
        </div>
      )}
    </div>
  )
}

export default InvitationsSection
