CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR(255) NOT NULL,
    username VARCHAR(64) UNIQUE NOT NULL,
    email VARCHAR(255) UNIQUE NULL,
    email_verified_at TIMESTAMP NULL,
    password VARCHAR(255) NOT NULL,
    subscription_status VARCHAR(50) NOT NULL DEFAULT 'active',
    is_admin BOOLEAN NOT NULL DEFAULT FALSE,
    catalog_permissions JSONB NULL,
    settings JSONB NULL,
    remember_token VARCHAR(100) NULL,
    created_at TIMESTAMP NULL DEFAULT NOW(),
    updated_at TIMESTAMP NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_username_unique ON users (username);

CREATE TABLE IF NOT EXISTS profiles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    avatar_url VARCHAR(500) NULL,
    is_kids BOOLEAN NOT NULL DEFAULT FALSE,
    pin VARCHAR(255) NULL,
    preferences JSONB NULL,
    created_at TIMESTAMP NULL DEFAULT NOW(),
    updated_at TIMESTAMP NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS media_catalog (
    jellyfin_item_id VARCHAR(32) PRIMARY KEY,
    title VARCHAR(255) NOT NULL,
    overview TEXT NULL,
    year INTEGER NULL,
    rating VARCHAR(50) NULL,
    genres JSONB NULL,
    type VARCHAR(50) NOT NULL,
    is_adult BOOLEAN NOT NULL DEFAULT FALSE,
    metadata JSONB NULL,
    synced_at TIMESTAMP NOT NULL DEFAULT NOW(),
    created_at TIMESTAMP NULL DEFAULT NOW(),
    updated_at TIMESTAMP NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_media_catalog_type_year ON media_catalog (type, year);
CREATE INDEX IF NOT EXISTS idx_media_catalog_is_adult ON media_catalog (is_adult);
CREATE INDEX IF NOT EXISTS idx_media_catalog_genres_gin ON media_catalog USING GIN (genres);

CREATE TABLE IF NOT EXISTS watch_history (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    jellyfin_item_id VARCHAR(32) NOT NULL REFERENCES media_catalog(jellyfin_item_id) ON DELETE CASCADE,
    position_seconds INTEGER NOT NULL DEFAULT 0,
    position_ticks BIGINT NOT NULL DEFAULT 0,
    percentage NUMERIC(5,2) NOT NULL DEFAULT 0,
    completed BOOLEAN NOT NULL DEFAULT FALSE,
    last_watched_at TIMESTAMP NOT NULL DEFAULT NOW(),
    created_at TIMESTAMP NULL DEFAULT NOW(),
    updated_at TIMESTAMP NULL DEFAULT NOW(),
    UNIQUE (profile_id, jellyfin_item_id)
);

CREATE TABLE IF NOT EXISTS my_list (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    jellyfin_item_id VARCHAR(32) NOT NULL REFERENCES media_catalog(jellyfin_item_id) ON DELETE CASCADE,
    added_at TIMESTAMP NOT NULL DEFAULT NOW(),
    created_at TIMESTAMP NULL DEFAULT NOW(),
    updated_at TIMESTAMP NULL DEFAULT NOW(),
    UNIQUE (profile_id, jellyfin_item_id)
);

INSERT INTO media_catalog (jellyfin_item_id, title, overview, year, rating, genres, type, metadata, synced_at, created_at, updated_at) VALUES
('f1a2b3c4d5e67890123456789abcdef1', 'Horizonte Cuántico', 'Una misión espacial descubre una anomalía temporal en órbita.', 2025, 'PG-13', '["Ciencia Ficción", "Drama"]'::jsonb, 'Movie', '{"Path": "/media/movies/Horizonte Cuantico (2025)/Horizonte Cuantico (2025).mp4", "DemoHlsUrl": "https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8"}'::jsonb, NOW(), NOW(), NOW()),
('f1a2b3c4d5e67890123456789abcdef2', 'Aventuras en la Nube', 'Película animada familiar sobre un pequeño robot mensajero.', 2024, 'G', '["Animación", "Comedia"]'::jsonb, 'Movie', '{"Path": "/media/movies/Aventuras en la Nube (2024)/Aventuras en la Nube (2024).mp4", "DemoHlsUrl": "https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8"}'::jsonb, NOW(), NOW(), NOW()),
('f1a2b3c4d5e67890123456789abcdef3', 'Código Silencioso', 'Thriller tecnológico sobre una red distribuida.', 2025, 'TV-MA', '["Acción", "Drama"]'::jsonb, 'Series', '{"Path": "/media/shows/Codigo Silencioso (2025)/Season 01/Codigo Silencioso - S01E01 - Inicio.mp4", "DemoHlsUrl": "https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8"}'::jsonb, NOW(), NOW(), NOW())
ON CONFLICT (jellyfin_item_id) DO NOTHING;

DO $$
DECLARE
    v_user_id UUID;
BEGIN
    SELECT id INTO v_user_id FROM users WHERE username = 'admin' OR email = 'admin@videotv.app' LIMIT 1;
    IF v_user_id IS NULL THEN
        INSERT INTO users (id, name, username, email, password, subscription_status, is_admin, settings, created_at, updated_at)
        VALUES (gen_random_uuid(), 'Admin VideoTV', 'admin', 'admin@videotv.app', crypt('admin123456', gen_salt('bf', 12)), 'active', TRUE, '{"theme":"dark"}'::jsonb, NOW(), NOW())
        RETURNING id INTO v_user_id;

        INSERT INTO profiles (id, user_id, name, avatar_url, is_kids, pin, preferences, created_at, updated_at)
        VALUES
            (gen_random_uuid(), v_user_id, 'Principal', 'https://api.dicebear.com/7.x/bottts/svg?seed=Principal&backgroundColor=0f172a', FALSE, NULL, '{"audio_language":"es"}'::jsonb, NOW(), NOW()),
            (gen_random_uuid(), v_user_id, 'Kids', 'https://api.dicebear.com/7.x/bottts/svg?seed=Kids&backgroundColor=14b8a6', TRUE, crypt('1234', gen_salt('bf', 12)), '{"audio_language":"es"}'::jsonb, NOW(), NOW());
    END IF;
END $$;
