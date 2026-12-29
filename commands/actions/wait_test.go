package actions

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/logrusorgru/aurora"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"

	"github.com/tenderly/tenderly-cli/commands"
	"github.com/tenderly/tenderly-cli/rest/client"
	"github.com/tenderly/tenderly-cli/rest/payloads"
	conjureactions "github.com/tenderly/tenderly-cli/rest/payloads/generated/actions"
)

// deployState is the answer of the API to one check of a deploy.
type deployState struct {
	requested bool
	failure   string
	err       error

	// The action, read only when the deploy ended without an error.
	status    string
	active    string
	actionErr error
}

var (
	running  = deployState{requested: true}
	deployed = deployState{status: "DEPLOYED", active: "version-a"}
	other    = deployState{status: "DEPLOYED", active: "version-of-another-deploy"}
)

func status(code int) error {
	return &client.StatusError{StatusCode: code, Message: "message"}
}

// fakeDeploys answers the checks of each action in order and repeats the last
// answer. Its clock moves only when the waiter sleeps or a read takes time.
type fakeDeploys struct {
	states   map[string][]deployState
	checks   map[string]int
	clock    time.Time
	readTime time.Duration
}

func (f *fakeDeploys) GetVersionDeploy(_, actionID, _ string) (*payloads.ActionVersionDeploy, error) {
	f.clock = f.clock.Add(f.readTime)
	f.checks[actionID]++
	state := f.current(actionID)
	if state.err != nil {
		return nil, state.err
	}
	version := &payloads.ActionVersionDeploy{DeployRequested: state.requested}
	if state.failure != "" {
		version.DeployError = &state.failure
	}
	return version, nil
}

func (f *fakeDeploys) GetActionDeploy(_, actionID string) (*payloads.ActionDeploy, error) {
	state := f.current(actionID)
	if state.actionErr != nil {
		return nil, state.actionErr
	}
	action := &payloads.ActionDeploy{Status: state.status}
	action.Version.ID = state.active
	return action, nil
}

func (f *fakeDeploys) current(actionID string) deployState {
	states := f.states[actionID]
	index := f.checks[actionID] - 1
	if index >= len(states) {
		index = len(states) - 1
	}
	return states[index]
}

// runWait waits for the deploys of actions named like their action id. Every
// version has the id "version-a".
func runWait(t *testing.T, f *fakeDeploys, timeout time.Duration) (failed []string, waited time.Duration, output string) {
	t.Helper()

	var out bytes.Buffer
	logger := logrus.StandardLogger()
	oldOut, oldFormatter := logger.Out, logger.Formatter
	logrus.SetOutput(&out)
	logrus.SetFormatter(&commands.TenderlyStandardFormatter{})
	oldColorizer := commands.Colorizer
	commands.Colorizer = aurora.NewAurora(false)
	defer func() {
		logrus.SetOutput(oldOut)
		logrus.SetFormatter(oldFormatter)
		commands.Colorizer = oldColorizer
	}()

	start := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	f.clock = start
	f.checks = map[string]int{}

	versions := map[string]conjureactions.Version{}
	for actionID := range f.states {
		versions[actionID] = conjureactions.Version{Id: "version-a", ActionId: actionID}
	}

	waiter := &deployWaiter{
		reader:      f,
		projectSlug: "account/project",
		timeout:     timeout,
		now:         func() time.Time { return f.clock },
		sleep:       func(d time.Duration) { f.clock = f.clock.Add(d) },
	}
	failed = waiter.wait(versions)
	return failed, f.clock.Sub(start), out.String()
}

func TestDeployWaiter(t *testing.T) {
	tests := []struct {
		name       string
		states     map[string][]deployState
		wantFailed []string
		wantWaited time.Duration
		wantOutput []string
	}{
		{
			name:       "deployed",
			states:     map[string][]deployState{"one": {running, running, deployed}},
			wantWaited: 45 * time.Second,
			wantOutput: []string{"one", "deployed"},
		},
		{
			name:       "failed",
			states:     map[string][]deployState{"one": {running, {failure: "the reason"}}},
			wantFailed: []string{"one"},
			wantWaited: 30 * time.Second,
			wantOutput: []string{"one", "actionId = one", "versionId = version-a", "the reason"},
		},
		{
			name: "one failure does not stop the wait for the others",
			states: map[string][]deployState{
				"one": {{failure: "the reason"}},
				"two": {running, running, running, deployed},
			},
			wantFailed: []string{"one"},
			wantWaited: time.Minute,
			wantOutput: []string{"the reason", "two"},
		},
		{
			name:       "an old error does not count while a deploy is requested",
			states:     map[string][]deployState{"one": {{requested: true, failure: "old"}, deployed}},
			wantWaited: 30 * time.Second,
		},
		{
			name:       "the action shows the new version one check later",
			states:     map[string][]deployState{"one": {running, other, deployed}},
			wantWaited: 45 * time.Second,
		},
		{
			name:       "replaced by a newer deploy",
			states:     map[string][]deployState{"one": {running, other}},
			wantFailed: []string{"one"},
			wantWaited: 45 * time.Second,
			wantOutput: []string{"replaced by a newer deploy"},
		},
		{
			name:       "replaced before the first deploy of the action ended",
			states:     map[string][]deployState{"one": {{status: "PUBLISHED", active: "version-a"}}},
			wantFailed: []string{"one"},
			wantWaited: 30 * time.Second,
			wantOutput: []string{"replaced by a newer deploy"},
		},
		{
			name: "errors that can pass are tried again",
			states: map[string][]deployState{"one": {
				{err: status(http.StatusTooManyRequests)},
				{err: status(http.StatusBadGateway)},
				{err: errors.New("connection refused")},
				{status: "DEPLOYED", active: "version-a", actionErr: status(http.StatusTooManyRequests)},
				deployed,
			}},
			wantWaited: 105 * time.Second,
			wantOutput: []string{
				"The request limit of the API is reached, the next check is in 30s.",
				"Couldn't read the state of the deploy of one, trying again: status code 502",
				"Couldn't read the state of the deploy of one, trying again: connection refused",
			},
		},
		{
			name:       "an error that does not pass ends the wait",
			states:     map[string][]deployState{"one": {{err: status(http.StatusForbidden)}}},
			wantFailed: []string{"one"},
			wantWaited: 15 * time.Second,
			wantOutput: []string{"can't read the state of the deploy", "status code 403"},
		},
		{
			name:       "the time is over",
			states:     map[string][]deployState{"one": {running}, "two": {deployed}},
			wantFailed: []string{"one"},
			wantWaited: 10 * time.Minute,
			wantOutput: []string{"not ended: 1", "did not end in 10m0s"},
		},
		{
			name:       "the API does not answer until the time is over",
			states:     map[string][]deployState{"one": {{err: errors.New("connection refused")}}},
			wantFailed: []string{"one"},
			wantWaited: 10 * time.Minute,
			wantOutput: []string{"the state of the deploy is not known after 10m0s", "connection refused"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			failed, waited, output := runWait(t, &fakeDeploys{states: tt.states}, 10*time.Minute)

			assert.Equal(t, tt.wantFailed, failed)
			assert.Equal(t, tt.wantWaited, waited)
			for _, want := range tt.wantOutput {
				assert.Contains(t, output, want)
			}
		})
	}
}

func TestDeployWaiterReadsEveryStateWhenTimeIsOver(t *testing.T) {
	states := map[string][]deployState{}
	for i := 0; i < 5; i++ {
		states[fmt.Sprintf("action-%d", i)] = []deployState{running, deployed}
	}

	// The second round starts exactly at the deadline.
	failed, waited, _ := runWait(t, &fakeDeploys{states: states, readTime: time.Second}, 25*time.Second)

	assert.Empty(t, failed)
	assert.Equal(t, 30*time.Second, waited)
}

func TestDeployWaiterStopsWhenTimeIsOverAndAPIDoesNotAnswer(t *testing.T) {
	states := map[string][]deployState{}
	for i := 0; i < 5; i++ {
		states[fmt.Sprintf("action-%d", i)] = []deployState{{err: errors.New("timeout")}}
	}

	failed, waited, _ := runWait(t, &fakeDeploys{states: states, readTime: 30 * time.Second}, 20*time.Second)

	assert.Len(t, failed, 5)
	assert.Equal(t, 45*time.Second, waited, "one read after the first 15 seconds, then no more")
}

func TestDeployWaiterSlowsDownWhenRequestLimitIsReached(t *testing.T) {
	limited := deployState{err: status(http.StatusTooManyRequests)}
	f := &fakeDeploys{states: map[string][]deployState{
		"one": {limited, limited, limited, limited, running, deployed},
	}}

	failed, waited, _ := runWait(t, f, time.Hour)

	assert.Empty(t, failed)
	// Pauses of 15, 30, 60, 120, 120 seconds, and 15 again after an answer.
	assert.Equal(t, 6*time.Minute, waited)
}

func TestDeployWaiterPrintsThePauseItMakes(t *testing.T) {
	states := map[string][]deployState{}
	for i := 0; i < 200; i++ {
		states[fmt.Sprintf("action-%d", i)] = []deployState{{err: status(http.StatusTooManyRequests)}, deployed}
	}

	_, _, output := runWait(t, &fakeDeploys{states: states}, 8*time.Minute)

	// The pause between two rounds is 200 seconds for 200 deploys, already
	// longer than the longest pause after a reached limit.
	assert.Contains(t, output, "the next check is in 3m20s.")
	assert.Contains(t, output, "the next check is in 1m20s.", "only the time that is left")
	assert.NotContains(t, output, "the next check is in 0s.")
}

func TestDeployWaiterNamesTheReasonWhenTheLastCheckFindsAnotherVersion(t *testing.T) {
	failed, _, output := runWait(t, &fakeDeploys{states: map[string][]deployState{"one": {running, other}}}, 30*time.Second)

	assert.Equal(t, []string{"one"}, failed)
	assert.Contains(t, output, "the deploy ended, but another version of the action was active after 30s")
}

func TestDeployWaiterEndsRoundWhenRequestLimitIsReached(t *testing.T) {
	f := &fakeDeploys{states: map[string][]deployState{
		"one":   {{err: status(http.StatusTooManyRequests)}, deployed},
		"two":   {deployed},
		"three": {deployed},
	}}

	failed, waited, _ := runWait(t, f, time.Hour)

	assert.Empty(t, failed)
	assert.Equal(t, 45*time.Second, waited)
	assert.Equal(t, map[string]int{"one": 2, "two": 1, "three": 1}, f.checks)
}

func TestDeployPollInterval(t *testing.T) {
	assert.Equal(t, 15*time.Second, deployPollInterval(1))
	assert.Equal(t, 15*time.Second, deployPollInterval(15))
	assert.Equal(t, 78*time.Second, deployPollInterval(78))
}

func TestValidateWaitFlags(t *testing.T) {
	assert.NoError(t, validateWaitFlags(false, false, defaultDeployWaitTimeout))
	assert.NoError(t, validateWaitFlags(true, false, defaultDeployWaitTimeout))
	assert.NoError(t, validateWaitFlags(true, true, time.Minute))
	assert.Error(t, validateWaitFlags(false, true, time.Minute))
	assert.Error(t, validateWaitFlags(true, true, 0))
	assert.Error(t, validateWaitFlags(true, true, -time.Minute))
}
