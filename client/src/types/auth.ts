export interface User {
  id: string
  email: string
  name: string
}

export interface Organization {
  id: string
  name: string
  slug: string
  user_limit?: number
  /** The signed-in user's role in this organization. */
  role?: MemberRole
}

export interface OrganizationMember {
  id: string
  organization_id: string
  user_id: string
  role: MemberRole
  user: User
}

/** A pending invitation, as admins see it. */
export interface Invitation {
  id: string
  email: string
  role: MemberRole
  expires_at: string
}

/** The token is only returned by self-hosted servers; hosted ones email it. */
export interface CreatedInvitation extends Invitation {
  emailed: boolean
  token?: string
}

/** What the holder of an invitation link sees before accepting. */
export interface InvitationDetails {
  organization: string
  email: string
  role: MemberRole
  has_account: boolean
}

export type MemberRole = 'OWNER' | 'ADMIN' | 'OPERATOR' | 'VIEWER'

export interface AuthTokens {
  access_token: string
  refresh_token: string
  user: User
}
