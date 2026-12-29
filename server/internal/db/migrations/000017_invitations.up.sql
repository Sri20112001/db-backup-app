-- Invitations: people join an organization by opening a one-time link and
-- choosing their own password, instead of an admin creating the account.
CREATE TABLE "invitations" (
  "id"              uuid PRIMARY KEY,
  "created_at"      timestamptz,
  "updated_at"      timestamptz,
  "deleted_at"      timestamptz,
  "organization_id" uuid        NOT NULL REFERENCES "organizations"("id") ON DELETE CASCADE,
  "email"           text        NOT NULL,
  "role"            text        NOT NULL,
  "token_hash"      text        NOT NULL,
  "expires_at"      timestamptz NOT NULL,
  "accepted_at"     timestamptz,
  "invited_by"      uuid
);
CREATE UNIQUE INDEX "idx_invitations_token_hash" ON "invitations" ("token_hash");
CREATE INDEX "idx_invitations_organization_id" ON "invitations" ("organization_id");
CREATE INDEX "idx_invitations_deleted_at" ON "invitations" ("deleted_at");
