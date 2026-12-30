package actions

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"github.com/tenderly/tenderly-cli/commands"
	"github.com/tenderly/tenderly-cli/rest/client"
	"github.com/tenderly/tenderly-cli/rest/payloads"
	conjureactions "github.com/tenderly/tenderly-cli/rest/payloads/generated/actions"
	"github.com/tenderly/tenderly-cli/userError"
)

const (
	waitTimeoutFlag = "wait-timeout"

	// Longer than the time limits of the API for the steps of a deploy together.
	defaultDeployWaitTimeout = 75 * time.Minute

	// The API limits the requests of one user, and the other jobs of that user
	// count toward the same limit. One command checks about 1 deploy per second,
	// and the same deploy at most every 15 seconds.
	minDeployPollInterval = 15 * time.Second
	deployPollSpacing     = time.Second

	// The pause doubles each time the API answers that the limit is reached,
	// so that many commands that run at the same time slow down together.
	maxDeployPollBackoff = 2 * time.Minute

	// Some CI systems stop a job that prints nothing for 10 minutes.
	deployProgressInterval = time.Minute
)

type deployStateReader interface {
	GetVersionDeploy(projectSlug, actionID, versionID string) (*payloads.ActionVersionDeploy, error)
	GetActionDeploy(projectSlug, actionID string) (*payloads.ActionDeploy, error)
}

// pendingDeploy is the deploy of one action that has not ended yet.
type pendingDeploy struct {
	name      string
	actionID  string
	versionID string

	// notActive is true when the last check found that the deploy ended, but
	// another version was the deployed one.
	notActive bool
	// readErr is the error of the last check, nil if the check had an answer.
	readErr error
}

type deployWaiter struct {
	reader      deployStateReader
	projectSlug string
	timeout     time.Duration

	now   func() time.Time
	sleep func(time.Duration)
}

func mustValidateWaitFlags(wait bool, timeoutSet bool, timeout time.Duration) {
	err := validateWaitFlags(wait, timeoutSet, timeout)
	if err != nil {
		userError.LogErrorf("invalid flags: %s", userError.NewUserError(err, err.Error()))
		os.Exit(1)
	}
}

func validateWaitFlags(wait bool, timeoutSet bool, timeout time.Duration) error {
	if timeoutSet && !wait {
		return errors.New("--wait-timeout can only be used together with --wait")
	}
	if wait && timeout <= 0 {
		return errors.New("--wait-timeout must be longer than 0, for example 45m")
	}
	return nil
}

func mustWaitForDeploys(
	reader deployStateReader,
	projectSlug string,
	versions map[string]conjureactions.Version,
	timeout time.Duration,
) {
	waiter := &deployWaiter{
		reader:      reader,
		projectSlug: projectSlug,
		timeout:     timeout,
		now:         time.Now,
		sleep:       time.Sleep,
	}

	failed := waiter.wait(versions)
	if len(failed) > 0 {
		logrus.Error(commands.Colorizer.Sprintf(
			"\n%d of %d actions deployed. Not deployed: %s",
			len(versions)-len(failed),
			len(versions),
			commands.Colorizer.Bold(commands.Colorizer.Red(strings.Join(failed, ", "))),
		))
		os.Exit(1)
	}

	logrus.Info(commands.Colorizer.Green(fmt.Sprintf("\nAll actions deployed (%d).", len(versions))))
}

// wait returns when the deploy of every version has ended or the time is over.
// It prints the result of each deploy and returns the names of the actions that
// are not deployed.
func (w *deployWaiter) wait(versions map[string]conjureactions.Version) []string {
	pending := make([]*pendingDeploy, 0, len(versions))
	for name, version := range versions {
		pending = append(pending, &pendingDeploy{name: name, actionID: version.ActionId, versionID: version.Id})
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].name < pending[j].name })

	logrus.Info(fmt.Sprintf("\nWaiting for the deploys to end (%d), at most %s:", len(pending), w.timeout))

	var failed []string
	start := w.now()
	deadline := start.Add(w.timeout)
	lastPrint := start
	backoff := time.Duration(0)
	for len(pending) > 0 && w.now().Before(deadline) {
		interval := maxDuration(deployPollInterval(len(pending)), backoff)
		w.sleep(minDuration(interval, deadline.Sub(w.now())))
		backoff = 0

		var next []*pendingDeploy
		for i, deploy := range pending {
			ended, err := w.check(deploy)
			if !ended {
				next = append(next, deploy)
				limited := isRequestLimit(deploy.readErr)
				if limited {
					backoff = maxDuration(interval, minDuration(2*interval, maxDeployPollBackoff))
				}
				// The last round starts when the time is over and reads every
				// state once more, but it stops if the API does not answer.
				timeOver := deploy.readErr != nil && !w.now().Before(deadline)
				if left := deadline.Sub(w.now()); limited && left > 0 {
					logrus.Warn(commands.Colorizer.Sprintf(
						"The request limit of the API is reached, the next check is in %s.",
						commands.Colorizer.Bold(commands.Colorizer.Yellow(minDuration(backoff, left).Round(time.Second).String())),
					))
				}
				if limited || timeOver {
					// The deploys that were not checked are the first ones of
					// the next round.
					unchecked := pending[i+1:]
					for _, d := range unchecked {
						d.readErr = deploy.readErr
					}
					next = append(append([]*pendingDeploy{}, unchecked...), next...)
					break
				}
				continue
			}

			lastPrint = w.now()
			if err != nil {
				failed = append(failed, deploy.name)
				printDeployFailed(deploy, err)
				continue
			}
			logrus.Info(commands.Colorizer.Sprintf(
				"- %s deployed", commands.Colorizer.Bold(commands.Colorizer.Green(deploy.name)),
			))
		}
		pending = next

		if len(pending) > 0 && w.now().Sub(lastPrint) >= deployProgressInterval {
			lastPrint = w.now()
			logrus.Info(fmt.Sprintf(
				"Still waiting after %s, not ended: %d", w.now().Sub(start).Round(time.Second), len(pending),
			))
		}
	}

	for _, deploy := range pending {
		failed = append(failed, deploy.name)
		printDeployFailed(deploy, w.timeoutError(deploy))
	}

	return failed
}

// check reads the state of a deploy once. It returns false while the deploy
// goes on, and also when the state could not be read but can be tried again.
// When it returns true, the error says why the version is not deployed.
func (w *deployWaiter) check(deploy *pendingDeploy) (bool, error) {
	deploy.readErr = nil

	version, err := w.reader.GetVersionDeploy(w.projectSlug, deploy.actionID, deploy.versionID)
	if err != nil {
		return deploy.readFailed(err)
	}
	if version.DeployRequested {
		deploy.notActive = false
		return false, nil
	}
	if version.DeployError != nil {
		return true, errors.New(*version.DeployError)
	}

	// The deploy ended without an error. That is also the state of a version
	// whose deploy was replaced by a newer one, so the action has to confirm it.
	action, err := w.reader.GetActionDeploy(w.projectSlug, deploy.actionID)
	if err != nil {
		return deploy.readFailed(err)
	}
	if action.IsDeployed(deploy.versionID) {
		return true, nil
	}

	// The API marks the deploy as ended just before it makes the version the
	// deployed one, so only the second check in a row is an answer.
	if !deploy.notActive {
		deploy.notActive = true
		return false, nil
	}
	return true, errors.New("replaced by a newer deploy of the same action")
}

func (d *pendingDeploy) readFailed(err error) (bool, error) {
	if isPermanent(err) {
		return true, errors.Wrap(err, "can't read the state of the deploy")
	}

	d.readErr = err
	if !isRequestLimit(err) {
		logrus.Warn(commands.Colorizer.Sprintf(
			"Couldn't read the state of the deploy of %s, trying again: %s",
			commands.Colorizer.Bold(commands.Colorizer.Yellow(d.name)),
			err,
		))
	}
	return false, nil
}

func (w *deployWaiter) timeoutError(deploy *pendingDeploy) error {
	if deploy.readErr != nil {
		return errors.Wrap(
			deploy.readErr,
			fmt.Sprintf("the state of the deploy is not known after %s, the last check failed", w.timeout),
		)
	}
	if deploy.notActive {
		return errors.Errorf("the deploy ended, but another version of the action was active after %s", w.timeout)
	}
	return errors.Errorf("the deploy did not end in %s, it can still end later", w.timeout)
}

// isPermanent reports whether the API would give the same answer again. A
// reached request limit, an error of the server and a network error can pass.
func isPermanent(err error) bool {
	var statusErr *client.StatusError
	if !errors.As(err, &statusErr) {
		return false
	}
	return statusErr.StatusCode >= 400 && statusErr.StatusCode < 500 &&
		statusErr.StatusCode != http.StatusRequestTimeout &&
		statusErr.StatusCode != http.StatusTooManyRequests
}

func isRequestLimit(err error) bool {
	var statusErr *client.StatusError
	return errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusTooManyRequests
}

func deployPollInterval(pending int) time.Duration {
	interval := time.Duration(pending) * deployPollSpacing
	if interval < minDeployPollInterval {
		return minDeployPollInterval
	}
	return interval
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func printDeployFailed(deploy *pendingDeploy, err error) {
	logrus.Error(commands.Colorizer.Sprintf(
		"- %s not deployed (actionId = %s, versionId = %s): %s",
		commands.Colorizer.Bold(commands.Colorizer.Red(deploy.name)),
		deploy.actionID,
		deploy.versionID,
		commands.Colorizer.Red(err.Error()),
	))
}
