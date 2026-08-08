CREATE TYPE user_role AS ENUM ('operator', 'admin', 'superadmin');

CREATE TABLE users (
    id            UUID         PRIMARY KEY DEFAULT uuidv7(),
    username      VARCHAR(50)  NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    role          user_role    NOT NULL,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT now(),

    CONSTRAINT users_username_key UNIQUE (username)
);
