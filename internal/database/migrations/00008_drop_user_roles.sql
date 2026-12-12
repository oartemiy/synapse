-- +goose Up
DROP TABLE user_roles;

-- +goose Down
CREATE TABLE user_roles (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('admin', 'member'))
);

-- The original role assignments are discarded by Up.
INSERT INTO user_roles (user_id, role)
SELECT id, 'member' FROM users;
