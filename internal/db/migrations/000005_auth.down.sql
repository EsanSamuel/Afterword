-- 000005_auth.down.sql
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS organization_members;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS invitations;
DROP TABLE IF EXISTS organizations;
DROP TYPE IF EXISTS user_role;