package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"shorten-url/api/routes"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gofiber/fiber/v3"
)

func clerkIssuer(key string) (string, error) {
	encoded, live := strings.CutPrefix(key, "pk_live_")
	if !live {
		var test bool
		encoded, test = strings.CutPrefix(key, "pk_test_")
		if !test {
			return "", errors.New("invalid CLERK_PUBLISHABLE_KEY")
		}
	}
	decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
	host, suffix := strings.CutSuffix(string(decoded), "$")
	if err != nil || !suffix || !strings.Contains(host, ".") || strings.ContainsAny(host, "/?#@:") {
		return "", errors.New("invalid CLERK_PUBLISHABLE_KEY")
	}
	issuer, err := url.Parse("https://" + host)
	if err != nil || issuer.Host != host {
		return "", errors.New("invalid CLERK_PUBLISHABLE_KEY")
	}
	return issuer.String(), nil
}

func clerkAuth(issuer, origin string) fiber.Handler {
	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 4 * time.Second})
	keys := oidc.NewRemoteKeySet(ctx, issuer+"/.well-known/jwks.json")
	return requireSession(oidc.NewVerifier(issuer, keys, &oidc.Config{
		// Clerk session tokens use azp for the browser origin in place of aud.
		SkipClientIDCheck: true,
	}), origin)
}

func requireSession(verifier *oidc.IDTokenVerifier, origin string) fiber.Handler {
	return func(c fiber.Ctx) error {
		c.Set(fiber.HeaderCacheControl, "no-store")
		parts := strings.Fields(c.Get(fiber.HeaderAuthorization))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || len(parts[1]) > 8192 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "sign in required"})
		}
		ctx, cancel := context.WithTimeout(c.Context(), 5*time.Second)
		defer cancel()
		token, err := verifier.Verify(ctx, parts[1])
		if err != nil || token.Subject == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid session"})
		}
		var session struct {
			Origin string `json:"azp"`
			ID     string `json:"sid"`
			Status string `json:"sts"`
		}
		if err := token.Claims(&session); err != nil || session.Origin != origin || session.ID == "" ||
			(session.Status != "" && session.Status != "active") {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid session"})
		}
		routes.SetAccountSubject(c, token.Subject)
		return c.Next()
	}
}
