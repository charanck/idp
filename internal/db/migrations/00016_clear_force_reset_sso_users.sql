-- +goose Up
-- SSO-provisioned accounts created before the "optional password" change were
-- flagged force_password_reset with the unusable-password sentinel. They have no
-- password to reset, and the flag bounced every SSO login (including service
-- application OIDC logins) to /password/change/. Clear it.
UPDATE users SET force_password_reset = false
WHERE password = '!unusable' AND force_password_reset = true;

-- +goose Down
-- Irreversible data fix; nothing to undo.
SELECT 1;
