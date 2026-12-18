package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var topicName = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,49}$")

// Only an explicit public topic leaves the machine. Never derive search terms
// from a private repository, the profile or a provider's response.
func (o options) candidates(ctx context.Context, topic string, ttl time.Duration, client *http.Client) (string, error) {
	if !topicName.MatchString(topic) {
		return "", fmt.Errorf("expected a public GitHub topic slug")
	}
	key := "topic-" + digest([]byte(topic))
	data, err := loadEntry(o.cache, key, ttl)
	if err != nil {
		return "", err
	}
	var names []string
	if data == nil {
		if o.plan {
			return "", fmt.Errorf("offline plan needs -fetch-research -topic %s first", topic)
		}
		params := url.Values{"q": {"topic:" + topic + " archived:false fork:false is:public"}, "per_page": {"3"}}
		req, err := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/search/repositories?"+params.Encode(), nil)
		if err != nil {
			return "", err
		}
		res, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return "", fmt.Errorf("GitHub topic search returned %d", res.StatusCode)
		}
		var result struct {
			Items []struct {
				FullName                string `json:"full_name"`
				Archived, Private, Fork bool
			}
			Incomplete bool `json:"incomplete_results"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&result); err != nil {
			return "", err
		}
		if result.Incomplete {
			return "", fmt.Errorf("incomplete topic search")
		}
		for _, item := range result.Items {
			if item.Private || item.Archived || item.Fork || !publicProject.MatchString(item.FullName) {
				continue
			}
			names = append(names, item.FullName)
		}
		if len(names) == 0 || len(names) > 3 {
			return "", fmt.Errorf("expected one to three public candidates")
		}
		data, err = json.Marshal(names)
		if err != nil {
			return "", err
		}
		if err := saveEntry(o.cache, key, data); err != nil {
			return "", err
		}
	} else if err := json.Unmarshal(data, &names); err != nil || len(names) == 0 || len(names) > 3 {
		return "", fmt.Errorf("invalid topic cache")
	}
	return strings.Join(names, ","), nil
}
