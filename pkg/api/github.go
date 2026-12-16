package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"golang.org/x/oauth2"
)

// Sign in with GitHub. GitHub is OAuth2, not OIDC: there is no ID token, nonce or auth_time, so
// the person is identified by the numeric id of GET /user (never the login name, which can be
// changed and then given to someone else), and the email comes from GET /user/emails. A GitHub
// sign-in cannot prove the person is at the keyboard now (there is no prompt=login or max_age),
// so it never opens sudo mode and is never used to confirm an identity.
const (
	githubProviderID = "github"
	githubName       = "GitHub"
	// githubIssuer only names the account space of the identities; GitHub has no issuer.
	githubIssuer = "https://github.com"
	// githubScopes lets the app read the email addresses with their verified flag.
	githubScopes      = "user:email"
	maxGitHubResponse = 1 << 20
)

// GitHubEndpoints are GitHub's addresses; Options.GitHubEndpoints replaces them in tests.
type GitHubEndpoints struct {
	AuthorizeURL string
	TokenURL     string
	// APIURL is the base of the REST API, without a trailing slash.
	APIURL string
}

var defaultGitHubEndpoints = GitHubEndpoints{
	AuthorizeURL: "https://github.com/login/oauth/authorize",
	TokenURL:     "https://github.com/login/oauth/access_token",
	APIURL:       "https://api.github.com",
}

// githubClaims exchanges the code (with the PKCE verifier, which GitHub checks) and reads the
// person's id, name and primary verified email with the access token, which is not kept.
func (s *Server) githubClaims(ctx context.Context, settings providerSettings, pending pendingOIDCLogin, code string) (oidcClaims, error) {
	ctx, cancel := oidcContext(ctx)
	defer cancel()
	config := oauthConfig(settings, s.github.oauthEndpoint())
	token, err := config.Exchange(ctx, code, oauth2.VerifierOption(pending.verifier))
	if err != nil {
		return oidcClaims{}, err
	}
	client := config.Client(ctx, token)
	client.Timeout = oidcHTTPTimeout

	var profile struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := getGitHubJSON(client, s.github.APIURL+"/user", &profile); err != nil {
		return oidcClaims{}, err
	}
	if profile.ID <= 0 {
		return oidcClaims{}, claimsRefusal("GitHub gave no user id")
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := getGitHubJSON(client, s.github.APIURL+"/user/emails", &emails); err != nil {
		return oidcClaims{}, err
	}
	claims := oidcClaims{Subject: strconv.FormatInt(profile.ID, 10), Name: profile.Name, PreferredUsername: profile.Login}
	// Only the primary address counts, and only when GitHub verified it: with an unverified or
	// no primary one the person can still log in to a linked account, but nothing is matched or created.
	for _, address := range emails {
		if address.Primary && address.Verified {
			claims.Email, claims.EmailVerified = normalizeEmail(address.Email), true
		}
	}
	return claims, nil
}

func (e GitHubEndpoints) oauthEndpoint() oauth2.Endpoint {
	return oauth2.Endpoint{AuthURL: e.AuthorizeURL, TokenURL: e.TokenURL}
}

func getGitHubJSON(client *http.Client, address string, into any) error {
	request, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return claimsRefusal(fmt.Sprintf("GitHub answered %s with status %d", request.URL.Path, response.StatusCode))
	}
	return json.NewDecoder(io.LimitReader(response.Body, maxGitHubResponse)).Decode(into)
}
