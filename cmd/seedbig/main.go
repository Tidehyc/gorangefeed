// Command seedbig bulk-loads synthetic users/videos/stats plus Redis timeline and hot-bucket
// entries so load tests run against a realistic data volume (10k-100k videos) instead of the
// 12-row demo seed. Bulk users share the demo password hash of alice (Passw0rd!) so multi-UID
// write tests can log in as any of them. Re-running is additive; -clean removes bulk rows first.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"

	"github.com/Tidehyc/gorangefeed/internal/infra/config"
)

func main() {
	configPath := flag.String("config", "configs/config.yaml", "config file path")
	nVideos := flag.Int("videos", 100000, "number of bulk videos to insert")
	nUsers := flag.Int("users", 1000, "number of bulk users (authors / likers)")
	clean := flag.Bool("clean", false, "delete existing bulk data before loading")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	db, err := sql.Open("mysql", cfg.MySQL.DSN())
	if err != nil {
		log.Fatalf("open mysql: %v", err)
	}
	defer db.Close()
	rdb := redis.NewClient(&redis.Options{Addr: cfg.Redis.Addr(), Password: cfg.Redis.Password, DB: cfg.Redis.DB})
	ctx := context.Background()

	if *clean {
		cleanBulk(ctx, db, rdb)
	}

	var aliceHash string
	if err := db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE username='alice'").Scan(&aliceHash); err != nil {
		log.Fatalf("alice must exist (run cmd/seed first): %v", err)
	}

	start := time.Now()
	userIDs := insertUsers(ctx, db, *nUsers, aliceHash)
	videoIDs := insertVideos(ctx, db, *nVideos, userIDs)
	insertStats(ctx, db, videoIDs)
	loadRedis(ctx, rdb, videoIDs)
	fmt.Printf("seedbig done: %d users, %d videos in %s\n", len(userIDs), len(videoIDs), time.Since(start).Round(time.Millisecond))
}

func cleanBulk(ctx context.Context, db *sql.DB, rdb *redis.Client) {
	// Redis first: drop timeline members and hot buckets that reference bulk videos.
	var maxBulkID int64
	_ = db.QueryRowContext(ctx,
		"SELECT COALESCE(MAX(v.id),0) FROM videos v JOIN users u ON u.id=v.author_id WHERE u.username LIKE 'bulk%'").Scan(&maxBulkID)
	if maxBulkID > 0 {
		var minBulkID int64
		_ = db.QueryRowContext(ctx,
			"SELECT COALESCE(MIN(v.id),0) FROM videos v JOIN users u ON u.id=v.author_id WHERE u.username LIKE 'bulk%'").Scan(&minBulkID)
		rdb.ZRemRangeByScore(ctx, "timeline:global", fmt.Sprint(minBulkID), fmt.Sprint(maxBulkID))
	}
	keys, _ := rdb.Keys(ctx, "feed:hot:*").Result()
	if len(keys) > 0 {
		rdb.Del(ctx, keys...)
	}
	for _, q := range []string{
		"DELETE vs FROM video_stats vs JOIN videos v ON v.id=vs.video_id JOIN users u ON u.id=v.author_id WHERE u.username LIKE 'bulk%'",
		"DELETE v FROM videos v JOIN users u ON u.id=v.author_id WHERE u.username LIKE 'bulk%'",
		"DELETE FROM users WHERE username LIKE 'bulk%'",
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			log.Fatalf("clean: %v", err)
		}
	}
	fmt.Println("cleaned previous bulk data")
}

func insertUsers(ctx context.Context, db *sql.DB, n int, passwordHash string) []int64 {
	const batch = 500
	for base := 0; base < n; base += batch {
		end := min(base+batch, n)
		var sb strings.Builder
		sb.WriteString("INSERT IGNORE INTO users (username, password_hash, nickname) VALUES ")
		args := make([]interface{}, 0, (end-base)*3)
		for i := base; i < end; i++ {
			if i > base {
				sb.WriteString(",")
			}
			sb.WriteString("(?,?,?)")
			name := fmt.Sprintf("bulk%05d", i+1)
			args = append(args, name, passwordHash, name)
		}
		if _, err := db.ExecContext(ctx, sb.String(), args...); err != nil {
			log.Fatalf("insert users: %v", err)
		}
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM users WHERE username LIKE 'bulk%' ORDER BY id")
	if err != nil {
		log.Fatalf("list bulk users: %v", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			log.Fatalf("scan user id: %v", err)
		}
		ids = append(ids, id)
	}
	return ids
}

func insertVideos(ctx context.Context, db *sql.DB, n int, authorIDs []int64) []int64 {
	const batch = 1000
	rng := rand.New(rand.NewSource(42))
	now := time.Now()
	var firstID int64
	for base := 0; base < n; base += batch {
		end := min(base+batch, n)
		var sb strings.Builder
		sb.WriteString("INSERT INTO videos (author_id, title, description, cover_url, play_url, duration_ms, status, published_at) VALUES ")
		args := make([]interface{}, 0, (end-base)*8)
		for i := base; i < end; i++ {
			if i > base {
				sb.WriteString(",")
			}
			sb.WriteString("(?,?,?,?,?,?,1,?)")
			author := authorIDs[i%len(authorIDs)]
			// Spread publish times over the past 72h so the timeline floor logic sees a
			// realistic age distribution instead of one giant same-second cohort.
			published := now.Add(-time.Duration(rng.Int63n(int64(72 * time.Hour))))
			args = append(args, author,
				fmt.Sprintf("bulk video %d", i+1), "synthetic load-test video",
				"/media/covers/seed/travel-01.jpg", "/media/videos/seed/travel-01.mp4",
				8000, published)
		}
		res, err := db.ExecContext(ctx, sb.String(), args...)
		if err != nil {
			log.Fatalf("insert videos: %v", err)
		}
		if base == 0 {
			firstID, _ = res.LastInsertId()
		}
		if (base/batch)%20 == 0 {
			fmt.Printf("videos %d/%d\n", end, n)
		}
	}
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = firstID + int64(i)
	}
	return ids
}

func insertStats(ctx context.Context, db *sql.DB, videoIDs []int64) {
	const batch = 1000
	rng := rand.New(rand.NewSource(7))
	for base := 0; base < len(videoIDs); base += batch {
		end := min(base+batch, len(videoIDs))
		var sb strings.Builder
		sb.WriteString("INSERT INTO video_stats (video_id, like_count, comment_count, view_count) VALUES ")
		args := make([]interface{}, 0, (end-base)*4)
		for i := base; i < end; i++ {
			if i > base {
				sb.WriteString(",")
			}
			sb.WriteString("(?,?,?,?)")
			// Power-law-ish engagement: most videos near zero, a long tail of hits.
			likes := int64(rng.Float64() * rng.Float64() * 20000)
			args = append(args, videoIDs[i], likes, likes/20, likes*15+int64(rng.Intn(500)))
		}
		if _, err := db.ExecContext(ctx, sb.String(), args...); err != nil {
			log.Fatalf("insert stats: %v", err)
		}
	}
}

func loadRedis(ctx context.Context, rdb *redis.Client, videoIDs []int64) {
	// Global timeline: score = video ID, matching timeline_store's Append semantics.
	const batch = 5000
	for base := 0; base < len(videoIDs); base += batch {
		end := min(base+batch, len(videoIDs))
		members := make([]redis.Z, 0, end-base)
		for _, id := range videoIDs[base:end] {
			members = append(members, redis.Z{Score: float64(id), Member: id})
		}
		if err := rdb.ZAdd(ctx, "timeline:global", members...).Err(); err != nil {
			log.Fatalf("zadd timeline: %v", err)
		}
	}

	// Hot buckets: give the newest 2000 videos engagement scores spread across the last
	// 60 minute buckets so ZUNIONSTORE merges a realistic member count.
	rng := rand.New(rand.NewSource(99))
	now := time.Now().UTC().Truncate(time.Minute)
	hot := videoIDs
	if len(hot) > 2000 {
		hot = hot[len(hot)-2000:]
	}
	pipe := rdb.Pipeline()
	for _, id := range hot {
		for b := 0; b < 3; b++ {
			minute := now.Add(-time.Duration(rng.Intn(60)) * time.Minute)
			key := "feed:hot:minute:" + minute.Format("200601021504")
			score := rng.Float64() * rng.Float64() * 100
			pipe.ZIncrBy(ctx, key, score, fmt.Sprint(id))
			pipe.Expire(ctx, key, 2*time.Hour)
		}
	}
	if _, err := pipe.Exec(ctx); err != nil {
		log.Fatalf("load hot buckets: %v", err)
	}
}
