package provider

import (
	webclient "axual-webclient"
	"errors"
	"net"
	"net/http"
	"strings"
)

// goneAnswers are the texts of the 400 that Platform Manager answers instead of a 404 for some
// resources that do not exist.
var goneAnswers = []string{
	"No such application access exists", // access grant
	"converted to null",                 // environment, schema version, deployment status
	"No Group found",                    // group delete
	"No application found",              // credential of a deleted application
	"Instance not found",                // schema registry (16.1.0) and Flink cluster of a deleted instance
	"Cluster not found",                 // the same for a deleted cluster
}

// isGone reports a 404, or the 400 that Platform Manager answers for some deleted resources.
func isGone(err error) bool {
	if errors.Is(err, webclient.NotFoundError) {
		return true
	}
	var httpErr *webclient.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest {
		return false
	}
	for _, answer := range goneAnswers {
		if strings.Contains(httpErr.Body, answer) {
			return true
		}
	}
	// Flink cluster: "Flink Cluster with ID <id> not found"
	return strings.Contains(httpErr.Body, "Flink Cluster with ID") && strings.Contains(httpErr.Body, "not found")
}

// ignoreGone returns nil when err only says the resource is already gone.
func ignoreGone(err error) error {
	if isGone(err) {
		return nil
	}
	return err
}

// isConflict reports a concurrent change of the same row, which a retry can fix. Platform Manager
// answers 409 "Could not commit changes", or 403 with the lock error: Spring's
// ObjectOptimisticLockingFailureException, or jakarta.persistence.OptimisticLockException when the
// write calls the JPA EntityManager directly, as the Instance update does. A database deadlock or lock
// wait timeout on MySQL also answers 403 (CannotAcquireLockException, PessimisticLockingFailureException,
// AXPD-12837). The database rolled the request back, so a retry is safe.
func isConflict(err error) bool {
	var httpErr *webclient.HTTPError
	if !errors.As(err, &httpErr) {
		return false
	}
	if httpErr.StatusCode == http.StatusConflict {
		return true
	}
	if httpErr.StatusCode != http.StatusForbidden {
		return false
	}
	for _, lockLost := range lockLostAnswers {
		if strings.Contains(httpErr.Body, lockLost) {
			return true
		}
	}
	return false
}

// isBusy reports that another action may still hold the deployment, so the same request can work
// a moment later: a conflict (409 "Another action on this application deployment is still running",
// or a lost lock), a request that timed out on the client, or a 504 from a proxy that gave up while
// Platform Manager still works on it.
func isBusy(err error) bool {
	if isConflict(err) {
		return true
	}
	var httpErr *webclient.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode == http.StatusGatewayTimeout
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// lockLostAnswers are the texts of the 403 that Platform Manager answers when a request lost a lock.
var lockLostAnswers = []string{
	"OptimisticLocking", "OptimisticLockException", "CannotAcquireLockException", "PessimisticLockingFailureException",
}

// isGrantClosed reports whether an access grant was revoked, rejected or cancelled.
func isGrantClosed(status string) bool {
	return status == "Revoked" || status == "Rejected" || status == "Cancelled"
}

// deploymentGone reports whether the deployment does not exist any more.
func deploymentGone(client *webclient.Client, id string) bool {
	_, err := client.GetApplicationDeployment(id)
	return isGone(err)
}

// isAlreadyStopped reports a STOP refused because the deployment is already STOPPED. The live
// status can still say Running for a moment, so it cannot tell this.
func isAlreadyStopped(err error) bool {
	var httpErr *webclient.HTTPError
	return errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusBadRequest &&
		strings.Contains(httpErr.Body, "in state STOPPED")
}
