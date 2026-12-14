package webclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
)

// Client represents an HTTP client configured to communicate with the API.
type Client struct {
	HTTPClient *http.Client
	ApiURL     string
	Realm      string

	grantActionsOnce sync.Once
	grantActions     chan struct{}

	oldGrantSearch atomic.Bool // set by grantSearch after a 404

	platformVersionMu sync.Mutex
	platformVersion   string // set by GetPlatformVersion
}

// maxGrantActions is how many approves, rejects, revokes and cancels the client sends at the same time,
// to protect Platform Manager: Terraform runs 10 operations at a time by default. In a load test (50
// approvals, 10 at once, Platform Manager 16.0.0, pool size 10) each approval held a database connection
// while it waited for another one, and the pool ran out. It is a race and doesn't happen every time.
const maxGrantActions = 4

// grantAction runs a grant approve, reject, revoke or cancel request, at most maxGrantActions at a time.
func (c *Client) grantAction(request func() error) error {
	c.grantActionsOnce.Do(func() { c.grantActions = make(chan struct{}, maxGrantActions) })
	c.grantActions <- struct{}{}
	defer func() { <-c.grantActions }()
	return request()
}

var NotFoundError = errors.New("resource not found")

// HTTPError is an answer with an unexpected status code. Match it with errors.As, not by its text.
type HTTPError struct {
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("status: %d, body: %s", e.StatusCode, e.Body)
}

var UnprocessableEntityError = errors.New("unprocessable entity")

// NewClient creates a new Client using the provided API URL, realm, and resolved credentials.
func NewClient(apiUrl string, realm string, credentials Credentials) (*Client, error) {
	client, err := SignIn(credentials)
	if err != nil {
		return nil, err
	}
	return &Client{
		HTTPClient: client,
		ApiURL:     apiUrl,
		Realm:      realm,
	}, nil
}

// doRequest performs the request and returns only the response body. Use
// doRequestWithHeaders when a response header (such as Location) is needed.
func (c *Client) doRequest(req *http.Request) ([]byte, error) {
	body, _, err := c.doRequestWithHeaders(req)
	return body, err
}

func (c *Client) doRequestWithHeaders(req *http.Request) ([]byte, http.Header, error) {
	log.Println("Executing HTTP request...")
	// The gateway reads this to pick the tenant realm, in every authentication mode.
	req.Header.Set("Realm", c.Realm)
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/hal+json")
	}

	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.HTTPClient.Do(req)
	if err != nil {
		log.Printf("Network error during HTTP request: %v", err)
		return nil, nil, err
	}
	if res == nil {
		return nil, nil, fmt.Errorf("received nil response from HTTP client")
	}
	// Platform Manager marks an endpoint it will remove with this header. The query is left out of the log.
	if res.Header.Get("Deprecation") != "" {
		log.Printf("[WARN] Deprecated Platform Manager call: %s %s", req.Method, req.URL.Path)
	}
	if res.StatusCode == http.StatusNotFound {
		return nil, nil, NotFoundError
	}
	defer func() {
		if closeErr := res.Body.Close(); closeErr != nil {
			fmt.Printf("warning: failed to close response body: %v\n", closeErr)
		}
	}()

	body, err := io.ReadAll(res.Body)
	if err != nil {
		log.Printf("Error reading response body: %v", err)
		return nil, nil, err
	}
	if res.StatusCode == http.StatusUnprocessableEntity {
		// Keep the body: it says why, for example which check of a Kafka Connect cluster failed.
		if len(bytes.TrimSpace(body)) == 0 {
			return nil, nil, UnprocessableEntityError
		}
		return nil, nil, fmt.Errorf("%w: %s", UnprocessableEntityError, body)
	}

	if res.StatusCode != http.StatusOK &&
		res.StatusCode != http.StatusNoContent &&
		res.StatusCode != http.StatusCreated &&
		res.StatusCode != http.StatusAccepted {
		log.Printf("Unexpected response status: %d, body: %s", res.StatusCode, body)
		return nil, nil, &HTTPError{StatusCode: res.StatusCode, Body: string(body)}
	}

	return body, res.Header, err
}

func (c *Client) RequestAndMap(method string, url string, reqBody io.Reader, header map[string]string, m interface{}) error {
	_, err := c.RequestAndMapWithHeaders(method, url, reqBody, header, m)
	return err
}

// RequestAndMapWithHeaders behaves like RequestAndMap but also returns the response headers,
// so callers can read values the API only exposes there (for example the Location header of a
// POST, which carries the Uid of the newly created resource).
func (c *Client) RequestAndMapWithHeaders(method string, url string, reqBody io.Reader, header map[string]string, m interface{}) (http.Header, error) {
	req, err := http.NewRequest(method, url, reqBody)

	if err != nil {
		log.Printf("Error creating HTTP request: %v", err)
		return nil, err
	}

	if header != nil {
		for key, value := range header {
			req.Header.Set(key, value)
		}
	}

	body, responseHeaders, err := c.doRequestWithHeaders(req)
	if err != nil {
		log.Printf("Error performing HTTP request: %v", err)
		return nil, err
	}

	if m != nil && len(body) > 0 {
		err = json.Unmarshal(body, &m)
		if err != nil {
			log.Printf("Error unmarshaling response body: %v", err)
			return responseHeaders, err
		}
	}

	return responseHeaders, nil
}
