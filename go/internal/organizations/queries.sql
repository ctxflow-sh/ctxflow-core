-- name: GetOrganization :one
SELECT id, name, slug, logo, created_at, metadata FROM organization WHERE id = @id;

-- name: GetOrganizationBySlug :one
SELECT id, name, slug, logo, created_at, metadata FROM organization WHERE slug = @slug;

-- name: InsertOrganization :one
INSERT INTO organization (id, name, slug, logo, created_at, metadata)
VALUES (@id, @name, @slug, sqlc.narg('logo'), @created_at, sqlc.narg('metadata'))
RETURNING id, name, slug, logo, created_at, metadata;

-- name: UpdateOrganization :one
-- Changes the fields that are given; the others stay.
UPDATE organization
SET name = COALESCE(sqlc.narg('name'), name),
    slug = COALESCE(sqlc.narg('slug'), slug),
    logo = COALESCE(sqlc.narg('logo'), logo),
    metadata = COALESCE(sqlc.narg('metadata'), metadata)
WHERE id = @id
RETURNING id, name, slug, logo, created_at, metadata;

-- name: CountOrganizationsOf :one
-- Every organization a user belongs to, deleted ones included: the limit counts them until they are purged.
SELECT count(*)::bigint FROM member WHERE user_id = @user_id;

-- name: ListLiveOrganizationsOf :many
-- The organizations of a user that are not marked deleted, oldest membership first.
SELECT o.id, o.name, o.slug, o.logo, o.created_at, o.metadata
FROM member m
JOIN organization o ON o.id = m.organization_id
WHERE m.user_id = @user_id AND NOT ctxflow_organization_deleted(o.id)
ORDER BY m.created_at, m.id;

-- name: DeletedOrganizationIDs :many
SELECT id FROM organization WHERE id = ANY (@ids::text[]) AND ctxflow_organization_deleted(id);

-- name: OrganizationIDsBySlug :many
SELECT id FROM organization WHERE slug = ANY (@slugs::text[]);

-- name: GetMember :one
-- The membership of a user in an organization, with the user.
SELECT m.id, m.organization_id, m.user_id, m.role, m.created_at, u.name AS user_name, u.email AS user_email, u.image AS user_image
FROM member m JOIN "user" u ON u.id = m.user_id
WHERE m.user_id = @user_id AND m.organization_id = @organization_id;

-- name: GetMemberByID :one
SELECT m.id, m.organization_id, m.user_id, m.role, m.created_at, u.name AS user_name, u.email AS user_email, u.image AS user_image
FROM member m JOIN "user" u ON u.id = m.user_id
WHERE m.id = @id;

-- name: GetMemberByEmail :one
SELECT m.id, m.organization_id, m.user_id, m.role, m.created_at, u.name AS user_name, u.email AS user_email, u.image AS user_image
FROM member m JOIN "user" u ON u.id = m.user_id
WHERE m.organization_id = @organization_id AND u.email = lower(@email::text);

-- name: ListMembers :many
SELECT m.id, m.organization_id, m.user_id, m.role, m.created_at, u.name AS user_name, u.email AS user_email, u.image AS user_image
FROM member m JOIN "user" u ON u.id = m.user_id
WHERE m.organization_id = @organization_id
ORDER BY m.created_at, m.id
LIMIT @page_limit OFFSET @page_offset;

-- name: CountMembers :one
SELECT count(*)::bigint FROM member WHERE organization_id = @organization_id;

-- name: InsertMember :one
INSERT INTO member (id, organization_id, user_id, role, created_at)
VALUES (@id, @organization_id, @user_id, @role, @created_at)
RETURNING id, organization_id, user_id, role, created_at;

-- name: UpdateMemberRole :one
UPDATE member SET role = @role WHERE id = @id RETURNING id, organization_id, user_id, role, created_at;

-- name: DeleteMember :exec
DELETE FROM member WHERE id = @id;

-- name: LockTransferMembers :many
-- The rows of the caller and of the target, in the order of member id, so two opposite transfers cannot deadlock.
SELECT id, user_id, role FROM member
WHERE organization_id = @organization_id AND (user_id = @user_id OR id = @member_id)
ORDER BY id
FOR UPDATE;

-- name: GetInvitation :one
SELECT id, organization_id, email, role, status, expires_at, created_at, inviter_id FROM invitation WHERE id = @id;

-- name: ListLivePendingInvitations :many
-- The pending invitations of an organization that did not expire; one email only when given.
SELECT id, organization_id, email, role, status, expires_at, created_at, inviter_id
FROM invitation
WHERE organization_id = @organization_id AND status = 'pending' AND expires_at > now()
  AND (sqlc.narg('email')::text IS NULL OR email = sqlc.narg('email')::text)
ORDER BY created_at, id;

-- name: InsertInvitation :one
INSERT INTO invitation (id, organization_id, email, role, status, expires_at, created_at, inviter_id)
VALUES (@id, @organization_id, @email, @role, 'pending', @expires_at, @created_at, @inviter_id)
RETURNING id, organization_id, email, role, status, expires_at, created_at, inviter_id;

-- name: SetInvitationStatus :one
-- Sets the status; with from_status it only changes an invitation that has it. No row when nothing changed.
UPDATE invitation SET status = @status
WHERE id = @id AND (sqlc.narg('from_status')::text IS NULL OR status = sqlc.narg('from_status')::text)
RETURNING id, organization_id, email, role, status, expires_at, created_at, inviter_id;

-- name: ExtendInvitation :exec
UPDATE invitation SET expires_at = @expires_at WHERE id = @id;

-- name: ListInvitations :many
SELECT id, organization_id, email, role, status, expires_at, created_at, inviter_id
FROM invitation WHERE organization_id = @organization_id ORDER BY created_at, id;

-- name: ListUserInvitations :many
SELECT i.id, i.organization_id, i.email, i.role, i.status, i.expires_at, i.created_at, i.inviter_id, o.name AS organization_name
FROM invitation i JOIN organization o ON o.id = i.organization_id
WHERE i.email = lower(@email::text) AND i.status = 'pending'
ORDER BY i.created_at, i.id;

-- name: GetInvitationPreview :one
-- What the page of an invitation shows: only for a pending invitation that did not expire, in a live organization.
SELECT o.name AS organization_name, u.email AS inviter_email, coalesce(i.role, 'member')::text AS role, i.email,
       EXISTS (SELECT 1 FROM "user" x WHERE x.email = lower(i.email)) AS account_exists
FROM invitation i
JOIN organization o ON o.id = i.organization_id
JOIN "user" u ON u.id = i.inviter_id
WHERE i.id = @id AND i.status = 'pending' AND i.expires_at > now() AND NOT ctxflow_organization_deleted(o.id);

-- name: GetInviterEmail :one
SELECT u.email FROM member m JOIN "user" u ON u.id = m.user_id
WHERE m.user_id = @user_id AND m.organization_id = @organization_id;

-- name: SetSessionActiveOrganization :exec
UPDATE session SET active_organization_id = sqlc.narg('organization_id'), updated_at = now() WHERE id = @session_id;

-- name: GetSessionActiveOrganization :one
SELECT active_organization_id FROM session WHERE id = @session_id;

-- name: UserIDByEmail :one
SELECT id FROM "user" WHERE email = lower(@email::text);

-- name: DeleteConsentsOf :exec
DELETE FROM oauth_consent WHERE user_id = @user_id AND reference_id = @organization_id;

-- name: DeleteRefreshTokensOf :exec
DELETE FROM oauth_refresh_token WHERE user_id = @user_id AND reference_id = @organization_id;

-- name: DeleteAccessTokensOf :exec
DELETE FROM oauth_access_token WHERE user_id = @user_id AND reference_id = @organization_id;
