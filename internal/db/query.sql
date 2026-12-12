-- name: Initialized :one
SELECT (owner_id IS NOT NULL)::boolean AS initialized FROM system_settings WHERE singleton;
-- name: History :many
SELECT h.revision,u.username,h.changed_at,h.snapshot->>'site_name' AS site_name FROM settings_history h JOIN users u ON u.id=h.actor ORDER BY h.revision DESC LIMIT 30;
-- name: CreateAdmin :one
INSERT INTO users(username,password_hash,is_admin,role) VALUES ($1,$2,true,'admin') RETURNING id;
-- name: Claim :execrows
UPDATE system_settings SET owner_id=$1 WHERE singleton AND owner_id IS NULL;
-- name: Credentials :one
SELECT id,password_hash FROM users WHERE username=$1 AND enabled;
-- name: NewSession :exec
INSERT INTO user_sessions(digest,user_id,expires_at) VALUES ($1,$2,now()+interval '12 hours');
-- name: Admin :one
SELECT u.id,u.username FROM users u JOIN user_sessions s ON s.user_id=u.id WHERE digest=$1 AND expires_at>now() AND u.is_admin;
-- name: Logout :exec
DELETE FROM user_sessions WHERE digest=$1 OR expires_at<=now();
-- name: Settings :one
SELECT site_name,theme,show_status,revision,cover_width,cover_quality,page_width,page_quality,workers,memory_mb,disk_gb,auto_clean FROM system_settings WHERE singleton;
-- name: Save :one
UPDATE system_settings SET site_name=$1,theme=$2,show_status=$3,revision=revision+1,
 cover_width=$5,cover_quality=$6,page_width=$7,page_quality=$8,workers=$9,memory_mb=$10,disk_gb=$11,auto_clean=$12
 WHERE singleton AND revision=$4 RETURNING revision;
-- name: Record :exec
INSERT INTO settings_history(revision,actor,snapshot) SELECT revision,sqlc.arg(actor)::uuid,to_jsonb(s)-'owner_id'-'singleton' FROM system_settings s WHERE singleton;
