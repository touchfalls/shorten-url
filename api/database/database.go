package database

import (
	"errors"
	"os"

	"github.com/go-redis/redis/v8"
)

type Store struct {
	Links  *redis.Client
	Stats  *redis.Client
	hosted bool
}

func Open(redisURL string) (*Store, error) {
	if redisURL == "" {
		return &Store{Links: CreateClient(0), Stats: CreateClient(1)}, nil
	}

	opts, err := redis.ParseURL(redisURL)
	if err != nil || opts.DB != 0 {
		return nil, errors.New("REDIS_URL must point to Redis database 0")
	}
	client := redis.NewClient(opts)
	return &Store{Links: client, Stats: client, hosted: true}, nil
}

func (s *Store) Close() {
	_ = s.Links.Close()
	if s.Stats != s.Links {
		_ = s.Stats.Close()
	}
}

func (s *Store) LinkKey(id string) string {
	if s.hosted {
		return "link:" + id
	}
	return id
}

func (s *Store) QuotaKey(subject string) string {
	if s.hosted {
		return "quota:" + subject
	}
	return subject
}

func (s *Store) CounterKey() string {
	if s.hosted {
		return "stats:counter"
	}
	return "counter"
}

func CreateClient(dbNo int) *redis.Client {
	rdb := redis.NewClient(&redis.Options{
		Addr:     os.Getenv("DB_ADDR"),
		Password: os.Getenv("DB_PASS"),
		DB:       dbNo,
	})
	return rdb
}
