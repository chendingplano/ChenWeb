package deployment

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
)

func TestTrackerCancelMarksRunningStepCancelledAndRestSkipped(t *testing.T) {
	tr := NewTracker([]PlanStep{{Key: "check"}, {Key: "pull"}, {Key: "install"}}, fixedNow)
	tr.Line("::step::check")
	tr.Line("::step::pull")
	if status := tr.Cancel(); status != StatusCancelled {
		t.Fatalf("Cancel = %q", status)
	}
	want := "check/=succeeded pull/=cancelled install/=skipped"
	if got := strings.Join(statuses(tr), " "); got != want {
		t.Fatalf("steps = %s\nwant    %s", got, want)
	}
}

func TestExecuteSplitsProgressLinesOnCarriageReturn(t *testing.T) {
	// rsync --progress rewrites one line with \r; each update must reach the tracker on its own.
	script := `echo '::step::pull'; printf '10%%\r20%%\r30%%\n'; printf 'last'`
	tr := NewTracker([]PlanStep{{Key: "pull"}}, time.Now)
	var mu sync.Mutex
	save := func([]Step) { mu.Lock(); mu.Unlock() }
	if code, err := Execute(exec.Command("bash", "-c", script), tr, save, 10*time.Millisecond); code != 0 || err != nil {
		t.Fatalf("Execute = %d, %v", code, err)
	}
	if got := tr.steps[0].Output; got != "10%\n20%\n30%\nlast\n" {
		t.Fatalf("pull output = %q", got)
	}
}

func TestCancelQueuedDeploymentSkipsPendingSteps(t *testing.T) {
	db, mock := newMock(t)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE kb.deployments SET status = 'cancelled'`).WithArgs(int64(9)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE kb.deployment_steps SET status = 'skipped'`).WithArgs(int64(9)).WillReturnResult(sqlmock.NewResult(0, 4))
	mock.ExpectCommit()
	ok, err := CancelQueuedDeployment(context.Background(), db, 9)
	if !ok || err != nil {
		t.Fatalf("CancelQueuedDeployment = %v, %v", ok, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCancelQueuedDeploymentLeavesClaimedRunAlone(t *testing.T) {
	db, mock := newMock(t)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE kb.deployments SET status = 'cancelled'`).WithArgs(int64(9)).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	ok, err := CancelQueuedDeployment(context.Background(), db, 9)
	if ok || err != nil {
		t.Fatalf("CancelQueuedDeployment = %v, %v", ok, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func expectDeployment(mock sqlmock.Sqlmock, status string, pid int) {
	now := time.Now()
	mock.ExpectQuery(`SELECT .* FROM kb.deployments WHERE id = \$1`).WithArgs(int64(9)).WillReturnRows(sqlmock.NewRows(
		[]string{"id", "archive_name", "build_number", "previous_build_number", "status", "error_message",
			"requested_by", "runner_pid", "requested_at", "started_at", "finished_at", "release_version", "previous_release_version"}).
		AddRow(9, "chenweb-deploy-20261116093000.tar.gz", "20261116093000", "", status, "", "x", pid, now, now, nil, "", ""))
	mock.ExpectQuery(`SELECT seq, step_key`).WithArgs(int64(9)).WillReturnRows(sqlmock.NewRows(
		[]string{"seq", "step_key", "step_arg", "status", "started_at", "finished_at", "output", "output_truncated"}))
}

func TestCancelDeploymentCancelsQueuedRun(t *testing.T) {
	mock, _ := setup(t, admin(), RoleDeploy)
	expectDeployment(mock, StatusQueued, 0)
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE kb.deployments SET status = 'cancelled'`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE kb.deployment_steps SET status = 'skipped'`).WillReturnResult(sqlmock.NewResult(0, 4))
	mock.ExpectCommit()
	code, _ := call(t, CancelDeployment, http.MethodPost, "/", "", "id", "9")
	if code != http.StatusAccepted {
		t.Fatalf("code = %d", code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCancelDeploymentRefusesFinishedRun(t *testing.T) {
	mock, _ := setup(t, admin(), RoleDeploy)
	expectDeployment(mock, StatusSucceeded, 0)
	code, out := call(t, CancelDeployment, http.MethodPost, "/", "", "id", "9")
	if code != http.StatusConflict || out["code"] != codeCancelInactive {
		t.Fatalf("code = %d, out = %v", code, out)
	}
}

func TestCancelDeploymentRefusesWhenUnitRunsAnotherProcess(t *testing.T) {
	// The unit's runner is not the one recorded for this deployment: signalling it would stop the wrong process.
	mock, log := setup(t, admin(), RoleDeploy)
	runCommand = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		log.calls = append(log.calls, strings.Join(append([]string{name}, args...), " "))
		return []byte("MainPID=4242\n"), nil
	}
	expectDeployment(mock, StatusRunning, 100)
	code, _ := call(t, CancelDeployment, http.MethodPost, "/", "", "id", "9")
	if code != http.StatusConflict {
		t.Fatalf("code = %d", code)
	}
}

func TestCancelDeploymentOnlyOnDeployMachine(t *testing.T) {
	setup(t, admin(), RoleBuild)
	if code, _ := call(t, CancelDeployment, http.MethodPost, "/", "", "id", "9"); code != http.StatusBadRequest {
		t.Fatalf("code = %d", code)
	}
}

func TestDeployUnitPID(t *testing.T) {
	old := runCommand
	t.Cleanup(func() { runCommand = old })
	for out, want := range map[string]int{"MainPID=4242\n": 4242, "MainPID=0\n": 0, "": 0} {
		runCommand = func(context.Context, string, string, ...string) ([]byte, error) { return []byte(out), nil }
		pid, err := DeployUnitPID(context.Background())
		if pid != want || (want == 0) != (err != nil) {
			t.Fatalf("DeployUnitPID(%q) = %d, %v", out, pid, err)
		}
	}
	runCommand = func(context.Context, string, string, ...string) ([]byte, error) { return nil, errors.New("no systemd") }
	if _, err := DeployUnitPID(context.Background()); err == nil {
		t.Fatal("want an error without systemd")
	}
}
