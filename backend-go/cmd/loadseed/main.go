package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"videotv-backend/internal/auth"
	"videotv-backend/internal/config"
)

type ExportUser struct {
	Username  string `json:"username"`
	Email     string `json:"email"`
	ProfileID string `json:"profile_id"`
	Token     string `json:"token"`
}

func main() {
	cfg := config.Load()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("db connect: %v", err)
	}
	defer pool.Close()

	genres := []string{"Acción", "Animación", "Comedia", "Drama", "Ciencia Ficción"}
	ratings := []string{"G", "PG", "PG-13", "R", "TV-MA"}

	// 1. Upsert 1,000 media_catalog items
	batch := &pgx.Batch{}
	itemIDs := make([]string, 0, 1000)
	for i := 1; i <= 1000; i++ {
		id := fmt.Sprintf("%032x", i)
		itemIDs = append(itemIDs, id)
		mtype := "Movie"
		if i > 700 {
			mtype = "Series"
		}
		gJSON, _ := json.Marshal([]string{genres[i%len(genres)], genres[(i+2)%len(genres)]})
		metaJSON, _ := json.Marshal(map[string]any{
			"PrimaryImageUrl":  fmt.Sprintf("https://images.unsplash.com/photo-1574375927938-d5a98e8ffe85?w=400&i=%d", i),
			"BackdropImageUrl": fmt.Sprintf("https://images.unsplash.com/photo-1574375927938-d5a98e8ffe85?w=1200&i=%d", i),
			"Path":             fmt.Sprintf("/media/movies/LoadTest-%d/LoadTest-%d.mp4", i, i),
		})
		batch.Queue(
			`INSERT INTO media_catalog (jellyfin_item_id, title, overview, year, rating, genres, type, metadata, synced_at, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8::jsonb, NOW(), NOW(), NOW())
			 ON CONFLICT (jellyfin_item_id) DO NOTHING`,
			id, fmt.Sprintf("%s LoadTest #%d", mtype, i), "Descripción sintética de carga.", 2000+(i%26), ratings[i%len(ratings)], string(gJSON), mtype, string(metaJSON),
		)
	}
	br := pool.SendBatch(ctx, batch)
	if err := br.Close(); err != nil {
		log.Fatalf("media seed: %v", err)
	}

	// 2. Clean previous loadtest users and insert 500 users + 2 profiles + history + my_list
	_, _ = pool.Exec(ctx, `DELETE FROM users WHERE email LIKE 'loadtest%@videotv.app'`)
	passHash, _ := auth.HashBcrypt("loadtest123")

	exported := make([]ExportUser, 0, 500)
	for u := 1; u <= 500; u++ {
		username := fmt.Sprintf("loadtest%d", u)
		email := fmt.Sprintf("loadtest%d@videotv.app", u)
		var userID, adultProfileID string
		err := pool.QueryRow(ctx,
			`INSERT INTO users (id, name, username, email, password, subscription_status, is_admin, settings, created_at, updated_at)
			 VALUES (gen_random_uuid(), $1, $2, $3, $4, 'active', false, '{"theme":"dark"}'::jsonb, NOW(), NOW())
			 RETURNING id::text`,
			fmt.Sprintf("Load User %d", u), username, email, passHash,
		).Scan(&userID)
		if err != nil {
			log.Fatalf("user insert: %v", err)
		}

		_ = pool.QueryRow(ctx,
			`INSERT INTO profiles (id, user_id, name, is_kids, preferences, created_at, updated_at)
			 VALUES (gen_random_uuid(), $1, 'Principal', false, '{"audio_language":"es"}'::jsonb, NOW(), NOW())
			 RETURNING id::text`,
			userID,
		).Scan(&adultProfileID)

		_, _ = pool.Exec(ctx,
			`INSERT INTO profiles (id, user_id, name, is_kids, preferences, created_at, updated_at)
			 VALUES (gen_random_uuid(), $1, 'Kids', true, '{"audio_language":"es"}'::jsonb, NOW(), NOW())`,
			userID,
		)

		for w := 0; w < 3; w++ {
			itemID := itemIDs[(u*3+w)%1000]
			_, _ = pool.Exec(ctx,
				`INSERT INTO watch_history (id, profile_id, jellyfin_item_id, position_seconds, position_ticks, percentage, completed, last_watched_at, created_at, updated_at)
				 VALUES (gen_random_uuid(), $1, $2, 300, 3000000000, 35.0, false, NOW(), NOW(), NOW())
				 ON CONFLICT DO NOTHING`,
				adultProfileID, itemID,
			)
		}

		for m := 0; m < 2; m++ {
			itemID := itemIDs[(u*5+m)%1000]
			_, _ = pool.Exec(ctx,
				`INSERT INTO my_list (id, profile_id, jellyfin_item_id, added_at, created_at, updated_at)
				 VALUES (gen_random_uuid(), $1, $2, NOW(), NOW(), NOW())
				 ON CONFLICT DO NOTHING`,
				adultProfileID, itemID,
			)
		}

		tok, err := auth.SignToken(cfg.JWTSecret, userID, username, false, 24*time.Hour)
		if err != nil {
			log.Fatalf("sign token: %v", err)
		}
		exported = append(exported, ExportUser{Username: username, Email: email, ProfileID: adultProfileID, Token: tok})
	}

	_ = os.MkdirAll("../benchmarks", 0755)
	uBytes, _ := json.MarshalIndent(exported, "", "  ")
	_ = os.WriteFile("../benchmarks/loadtest_users.json", uBytes, 0644)
	iBytes, _ := json.MarshalIndent(itemIDs[:200], "", "  ")
	_ = os.WriteFile("../benchmarks/loadtest_items.json", iBytes, 0644)

	fmt.Println("Seeded 1,000 videos, 500 users, 1,000 profiles and 500 JWT tokens.")
}
