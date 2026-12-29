import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { Loader2 } from 'lucide-react'
import { authApi, invitationApi, orgApi } from '@/services/api'
import { useAuthStore } from '@/store/authStore'
import { useUIStore } from '@/store/uiStore'
import { Logo } from '@/components/ui/Logo'
import type { InvitationDetails } from '@/types'

const InvitePage = () => {
  const navigate = useNavigate()
  const { setCurrentOrg } = useAuthStore()
  const { addToast } = useUIStore()
  // After "#", so the token never reaches a server log.
  const [token] = useState(() => window.location.hash.slice(1))
  const [invite, setInvite] = useState<InvitationDetails | null>(null)
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [isLoading, setIsLoading] = useState(false)
  const [error, setError] = useState(token ? '' : 'This invitation link is incomplete. Open the full link you were sent.')

  useEffect(() => {
    if (!token) return
    let active = true
    invitationApi.lookup(token)
      .then((details) => { if (active) setInvite(details) })
      .catch((err: unknown) => { if (active) setError(err instanceof Error ? err.message : 'Could not open the invitation') })
    return () => { active = false }
  }, [token])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!invite) return
    setError('')
    setIsLoading(true)
    try {
      const { organization_id } = await invitationApi.accept(token, name.trim(), password)
      // Replaces whoever was signed in here before.
      await authApi.login(invite.email, password)
      const org = (await orgApi.list()).find((o) => o.id === organization_id)
      if (org) setCurrentOrg(org)
      addToast('success', `Welcome to ${invite.organization}`)
      navigate('/', { replace: true })
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : 'Could not accept the invitation')
    } finally {
      setIsLoading(false)
    }
  }

  const inputCls = 'w-full h-9 px-3 rounded-lg border border-surface-variant bg-surface-container-low text-[14px] text-on-surface focus:outline-none focus:ring-2 focus:ring-primary/20 focus:border-primary transition-all'
  const labelCls = 'block text-[13px] font-medium text-on-surface-variant mb-1.5'

  return (
    <div className="min-h-screen bg-surface-container-low flex items-center justify-center px-4">
      <div className="w-full max-w-[420px] bg-surface-container-lowest rounded-xl border border-surface-variant shadow-[0_4px_24px_rgba(20,27,43,0.08)] p-8">
        <div className="flex items-center gap-3 mb-8">
          <div className="w-10 h-10 rounded-xl bg-surface-container-highest flex items-center justify-center border border-outline-variant/30 shadow-inner">
            <Logo className="w-6 h-6" />
          </div>
          <div>
            <h1 className="text-[20px] font-semibold text-on-surface tracking-tight">VaultGuard</h1>
            <p className="text-[12px] text-on-surface-variant">Backup & Recovery Platform</p>
          </div>
        </div>

        {error && (
          <div role="alert" className="mb-4 px-3 py-2.5 rounded-lg bg-error-container border border-error text-on-error-container text-[13px]">
            {error}
          </div>
        )}

        {!invite && !error && (
          <div className="flex items-center gap-2 text-[13px] text-on-surface-variant">
            <Loader2 size={14} className="animate-spin" /> Opening your invitation…
          </div>
        )}

        {invite && (
          <>
            <h2 className="text-[18px] font-semibold text-on-surface mb-1">Join {invite.organization}</h2>
            <p className="text-[13px] text-on-surface-variant mb-6">
              {invite.has_account
                ? 'You already have an account. Enter its password to join.'
                : 'Choose a password to create your account.'}
            </p>
            <form onSubmit={handleSubmit} className="flex flex-col gap-4">
              <div>
                <label className={labelCls} htmlFor="invite-email">Username or Email</label>
                <input id="invite-email" type="text" value={invite.email} readOnly autoComplete="username" className={`${inputCls} text-on-surface-variant`} />
              </div>
              {!invite.has_account && (
                <div>
                  <label className={labelCls} htmlFor="invite-name">Full name</label>
                  <input id="invite-name" type="text" value={name} onChange={(e) => setName(e.target.value)} required autoComplete="name" className={inputCls} />
                </div>
              )}
              <div>
                <label className={labelCls} htmlFor="invite-password">Password</label>
                <input
                  id="invite-password"
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  required
                  minLength={8}
                  maxLength={72}
                  autoComplete={invite.has_account ? 'current-password' : 'new-password'}
                  className={inputCls}
                />
              </div>
              <button type="submit" disabled={isLoading} className="w-full h-10 rounded-lg bg-primary text-on-primary text-[13px] font-medium hover:bg-primary/90 transition-colors disabled:opacity-60 flex items-center justify-center gap-2">
                {isLoading && <Loader2 size={14} className="animate-spin" />}
                Join organization
              </button>
            </form>
          </>
        )}

        <p className="mt-6 text-center text-[13px]">
          <Link to="/login" className="text-primary hover:underline font-medium">Go to sign in</Link>
        </p>
      </div>
    </div>
  )
}

export default InvitePage
