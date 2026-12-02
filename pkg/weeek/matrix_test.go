package weeek

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The traceability matrix of the WEEEK sync (spec testing.md, "Матрица
// прослеживаемости"): every statement of an acceptance line has a test, and a
// row that names a test that does not exist is a defect of the matrix, not a
// debt. This file is the matrix in the form a test can check: each row names
// the tests that prove it, and the test below fails when a named test is gone
// (renamed, deleted) or a row of the matrix has none.
//
// It proves that the named tests EXIST, not that they pass: the layers run in
// their own jobs (`task test`, `task test:race`, `mongo-conformance`,
// `studio:test`).
//
// Rows whose proof is a review of the diff (О8) say so in matrixReviewed; the
// matrix check does not hide them.

type matrixTest struct {
	// pkg is the directory of the test, from the root of the repository.
	pkg string
	// name is a Go test function; for a studio test (the directory ends in a
	// file) it is a text the file must contain.
	name string
}

func gt(pkg, name string) matrixTest { return matrixTest{pkg: pkg, name: name} }

const (
	pWeeek     = "pkg/weeek"
	pReconcile = "pkg/weeek/reconcile"
	pWorker    = "pkg/weeek/worker"
	pAPI       = "pkg/weeek/api"
	pBinding   = "pkg/weeek/binding"
	pClient    = "pkg/weeek/client"
	pToken     = "pkg/weeek/token"
	pServer    = "pkg/server"
	pCLI       = "pkg/cli"
	pCmd       = "cmd/iterion"

	sScreen = "studio/src/views/Board/weeek/SettingsSection.test.tsx"
	sModel  = "studio/src/views/Board/weeek/settingsModel.test.ts"
)

// matrixRows is the matrix: the id of a row, and the tests that prove it. A
// test that proves several rows stands in each of them.
var matrixRows = map[string][]matrixTest{
	"ФТ-1.1":  {gt(pWeeek, "TestService_NoBindingForTenMinutesMakesNoClientAndNoCall"), gt(pWeeek, "TestService_ADisabledBindingForTenMinutesMakesNoClientAndNoCall")},
	"ФТ-1.2":  {gt(pWeeek, "TestService_DisablingTheBindingStopsThePassesAndKeepsTheCards"), gt(pAPI, "TestR8R9_AreIdempotentAndDisableKeepsTheCards")},
	"ФТ-2.1":  {gt(sScreen, "ФТ-2.1: token → project → board"), gt(pAPI, "TestSequence_TokenListsBindEnable_OnTheRealHandlers"), gt(pServer, "TestWeeekRoutes_TheSequenceOnTheRealServer")},
	"ФТ-2.2":  {gt(pAPI, "TestR6_ASecondBindingIsRefusedBeforeAnyRead"), gt(pBinding, "TestBindingContract_Memory")},
	"ФТ-2.3":  {gt(pServer, "TestCoexistence_FT23_AMoveInWEEEKReachesTheGitHubBoardAndAMoveOnGitHubReachesWEEEK"), gt(pServer, "TestCoexistence_FT23_AStateNoMapCarriesEndsTheChain")},
	"ФТ-3.1":  {gt(pAPI, "TestR2_EachRefusalIsDistinctAndWritesNothing"), gt(pClient, "TestToken_ATokenTheServerDoesNotKnowIsRejectedOnTheFirstCall"), gt(pClient, "TestErrorTexts_MatchGoldenG5")},
	"ФТ-3.2":  {gt(pAPI, "TestR2_EachRefusalIsDistinctAndWritesNothing"), gt(pClient, "TestErrors_ACutConnectionAndACutBodyAreUnavailableAndStopTheClient"), gt(pClient, "TestErrorTexts_MatchGoldenG5")},
	"ФТ-3.3":  {gt(pAPI, "TestLists_QueryParametersAndRefusals"), gt(pAPI, "TestSequence_TokenListsBindEnable_OnTheRealHandlers"), gt(sScreen, "ФТ-3.3/3.4")},
	"ФТ-3.4":  {gt(pToken, "TestWarning_TextsAreFixedAndLanguageFollowsTheInterface"), gt(pCmd, "TestWeeekCLI_TokenWarningIsOnStandardErrorOnlyByEveryWayIn"), gt(sScreen, "ФТ-3.3/3.4")},
	"ФТ-4.1":  {gt(pBinding, "TestBindingContract_Memory"), gt(pAPI, "TestR6_TheFirstLayerListsEveryViolationAndReadsNothing"), gt(sModel, "marks BOTH rows when a state is chosen twice")},
	"ФТ-4.2":  {gt(pReconcile, "TestPlan_S10_AStateWithoutAColumnWritesNothing"), gt(pReconcile, "TestStageB_ACardMovedToAStateWithoutAColumnWritesNothing")},
	"ФТ-5.1":  {gt(pReconcile, "TestImport_FiveOpenAndThreeCompletedTasksGiveExactlyFiveCardsInInbox")},
	"ФТ-5.2":  {gt(pReconcile, "TestImport_APassOverAnUnchangedStateWritesNothingAnywhere"), gt(pReconcile, "TestGuardO3_AHundredPassesAfterTheImportCreateNoCardAndTouchNoBlocker")},
	"ФТ-5.3":  {gt(pReconcile, "TestImport_AChangeOfTheEntryStateBetweenPassesAppliesOnlyToNewCards")},
	"ФТ-6.1":  {gt(pReconcile, "TestStageB_ACardMovedInIterionPutsTheTaskInTheColumnOfItsStateWithOneConfirmingRead"), gt(pWeeek, "TestService_RollbackAndReturnContinueFromTheAgreedValuesOfTheLinks")},
	"ФТ-6.2":  {gt(pReconcile, "TestPlan_S4_BothSidesSayTheSameAndNothingIsWritten"), gt(pReconcile, "TestPlan_S11_TheStatesAreEqualOnlyTheFlagIsProjected"), gt(pReconcile, "TestStatus_S11_BothSidesMovedToTheSameStateAndNothingIsWritten")},
	"ФТ-7.1":  {gt(pReconcile, "TestPlan_S5_ATaskMovedIsCarriedToTheCardWithTheReasonWeeekMoved"), gt(pReconcile, "TestStatus_S5_ATaskMovedIsCarriedToTheCardWithTheReasonWeeekMoved")},
	"ФТ-7.2":  {gt(pReconcile, "TestPlan_S7_AParkedCardWhoseTaskLeftTheParkingIsReopened"), gt(pReconcile, "TestStatus_S7_AParkedCardWhoseTaskLeftTheParkingIsReopened")},
	"ФТ-7.3":  {gt(pReconcile, "TestPlan_S12_ACardParkedByADecisionStaysParkedWhenTheTaskLeftTheParking"), gt(pReconcile, "TestStatus_S12_ACardParkedByADecisionStaysParkedWhenTheTaskLeftTheParking")},
	"ФТ-7.4":  {gt(pReconcile, "TestPlan_S8_AParkedCardWithACompletedTaskStaysParked"), gt(pReconcile, "TestStatus_S8_AParkedCardWithACompletedTaskStaysParked")},
	"ФТ-7.5":  {gt(pReconcile, "TestPlan_S6_ATaskMovedOutOfDoneDoesNotReopenTheCardAndIsAlignedBack"), gt(pReconcile, "TestStatus_S6_ATaskMovedOutOfDoneDoesNotReopenTheCard")},
	"ФТ-8.1":  {gt(pReconcile, "TestPlan_S13_TheNewerMoveWins_TheCardWhenItIsLater"), gt(pReconcile, "TestPlan_S13_TheNewerMoveWins_WEEEKWhenItIsLater")},
	"ФТ-8.2":  {gt(pReconcile, "TestPlan_S13_ATieGoesToWEEEK"), gt(pReconcile, "TestPlan_S13_AnUnknownTimeGoesToWEEEK")},
	"ФТ-8.3":  {gt(pReconcile, "TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard")},
	"ФТ-9.1":  {gt(pReconcile, "TestPlan_S1_ForcedDoneOfEachStateNotInWorkWhenTheTaskIsCompleted"), gt(pReconcile, "TestStatus_S1_ACardNotInWorkWhoseTaskIsCompletedIsClosedWithoutAWriteToWEEEK")},
	"ФТ-9.2":  {gt(pReconcile, "TestPlan_S1_TheStatesInWorkAreNotClosed"), gt(pReconcile, "TestStatus_S1_TheStatesInWorkAreNotClosed")},
	"ФТ-10.1": {gt(pReconcile, "TestPlan_S6_ATaskMovedOutOfDoneDoesNotReopenTheCardAndIsAlignedBack"), gt(pReconcile, "TestStageB_ATaskMovedOutOfDoneIsPutBackInItsColumnAndTheRefusalIsRecorded")},
	"ФТ-10.2": {gt(pReconcile, "TestPlan_S2_AReopenedCardIsNotClosedAgainBeforeTheProjectionRuns"), gt(pReconcile, "TestPlan_S10_AReopenClearsTheFlagFirstThenMovesTheColumn")},
	"ФТ-11.1": {gt(pReconcile, "TestImport_DeletedAndVanishedTasksLeaveTheirCardsAloneAndAReturnedTaskIsNotDuplicated"), gt(pReconcile, "TestPlan_S0_ATaskTheSnapshotLacksIsSkippedAndTheCardIsNotTouched")},
	"ФТ-11.2": {gt(pReconcile, "TestImport_DeletedAndVanishedTasksLeaveTheirCardsAloneAndAReturnedTaskIsNotDuplicated")},
	"ФТ-11.3": {gt(pReconcile, "TestPass_AMissingBoardOrProjectSuspendsTheBindingAndWritesNothing"), gt(pAPI, "TestSuspended_R1ShowsItR7KeepsItAndR8Resumes")},
	"ФТ-11.4": {gt(pReconcile, "TestPass_503IsWEEEKUnavailableAndDoesNotSuspend")},
	"ФТ-12.1": {gt(pAPI, "TestR6_TheIntervalDefaultAndTheFloor"), gt(pCmd, "TestWeeekCLI_AcceptanceOfTheTokenAndOfTheInterval"), gt(pCLI, "TestParseWeeekInterval_WholeSecondsAndNeverOff")},
	"ФТ-12.2": {gt(pAPI, "TestR6_TheIntervalDefaultAndTheFloor"), gt(pBinding, "TestBindingContract_Memory")},
	"ФТ-12.3": {gt(pWeeek, "TestGuardO5_TheWordIsOnlyInTheClosedListOfPlaces"), gt(pWeeek, "TestGuardO7_TheRoutesAreExactlyR1ToR10AndThereIsNoWebhook")},
	"ФТ-13.1": {gt(pReconcile, "TestPlan_S10_ATaskOnlyRenamedChangesNothing")},
	"ФТ-13.2": {gt(pReconcile, "TestImport_ACardHasNoLabelsNeitherATrustStampNorAMarkOfTheSource")},
	"ФТ-14.1": {gt(pReconcile, "TestPass_401WithAnUnchangedTokenSuspendsWithTheTokenReasonAndLeaksNothing"), gt(pAPI, "TestStateDocuments_MatchGoldenG2")},
	"ФТ-14.2": {gt(pReconcile, "TestPass_429WithRetryAfterPausesUntilTheHintAndKeepsTheBindingOn"), gt(pReconcile, "TestPass_5xxWithoutAHintPausesByTheGrowingSeriesUpToTheCeiling"), gt(pWorker, "TestReplicas_Memory")},
	"ФТ-14.3": {gt(pServer, "TestGuardO2_TheTokenIsFoundNowhereAfterTheWholeScenario"), gt(pClient, "TestErrorTexts_MatchGoldenG5")},
	"ФТ-15.1": {gt(pReconcile, "TestStageB_AColumnAndTheFlagOfDoneAreWrittenColumnFirstAndTheFlagLast"), gt(pReconcile, "TestPlan_S10_DoneSetsTheFlagWhetherOrNotDoneHasAColumn")},
	"ФТ-15.2": {gt(pReconcile, "TestStageB_AReopenedCardClearsTheFlagFirstAndMovesTheColumnLast")},
	"ФТ-15.3": {gt(pReconcile, "TestPlan_AfterAnItemIsCarriedOutTheNextPlanOfTheSameCardWritesNothing"), gt(pReconcile, "TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard")},
	"ФТ-15.4": {gt(pReconcile, "TestStatus_S1_ACardNotInWorkWhoseTaskIsCompletedIsClosedWithoutAWriteToWEEEK")},
	"ФТ-16.1": {gt(pReconcile, "TestImport_TwoHundredFiftyTasksAtAPageOfHundredAreThreeListRequestsAndExactly250Cards")},
	"ФТ-16.2": {gt(pReconcile, "TestImport_AFailureOfAnyPageCreatesNoCardAndThePassAfterItCreatesAll")},
	"ФТ-17.1": {gt(pReconcile, "TestImport_SubtasksAreOrdinaryCardsAndACompletedSubtaskGetsNone")},
	"ФТ-17.2": {gt(pReconcile, "TestImport_SubtasksAreOrdinaryCardsAndACompletedSubtaskGetsNone")},
	"ФТ-17.3": {gt(pReconcile, "TestGuardO3_AHundredPassesAfterTheImportCreateNoCardAndTouchNoBlocker")},
	"ФТ-18.1": {gt(pReconcile, "TestStageB_ASuccessThatChangedNothingIsNotConfirmedAndNothingAdvances"), gt(pClient, "TestConfirm_SuccessWithoutChangeIsAWriteNotConfirmed")},
	"ФТ-18.2": {gt(pReconcile, "TestStageB_TheThirdPassInARowWithTheSameUnconfirmedWriteSuspendsTheBinding"), gt(pReconcile, "TestPass_TheThirdUnconfirmedWriteInARowSuspendsWithWriteUnconfirmed")},
	"ФТ-18.3": {gt(pClient, "TestConfirm_ExactlyOneReadPerTaskWithWrites")},
	"ФТ-19.1": {gt(pReconcile, "TestBlockers_ParentAndTwoOpenSubtasksGiveThreeCardsAndTheParentBlockedByBoth"), gt(pReconcile, "TestBlockers_TheExampleOfTheAcceptance")},
	"ФТ-19.2": {gt(pReconcile, "TestBlockers_TheAdmissionOfTheParentIsShutUntilBothSubtasksAreDone")},
	"ФТ-19.3": {gt(pReconcile, "TestBlockers_TheExampleOfTheAcceptance")},
	"ФТ-19.4": {gt(pReconcile, "TestImport_SubtasksAreOrdinaryCardsAndACompletedSubtaskGetsNone")},
	"ФТ-19.5": {gt(pReconcile, "TestGuardO3_AHundredPassesAfterTheImportCreateNoCardAndTouchNoBlocker")},

	"НФТ-1.1": {gt(pServer, "TestGuardO2_TheTokenIsFoundNowhereAfterTheWholeScenario")},
	"НФТ-1.2": {gt(pToken, "TestTokenRecord_LocalStores"), gt(pToken, "TestTokenRecord_Mongo")},
	"НФТ-2.1": {gt(pReconcile, "TestStatus_AStateWithoutNewDivergencesWritesNothingToEitherBoard"), gt(pReconcile, "TestImport_APassOverAnUnchangedStateWritesNothingAnywhere")},
	"НФТ-2.2": {gt(pReconcile, "TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard")},
	"НФТ-2.3": {gt(pReconcile, "TestPass_TheOperatorChangesTheBoardDuringThePassAndItsResultIsRejectedByTheAddress"), gt(pBinding, "TestBindingContract_Memory")},
	"НФТ-3.1": {gt(pBinding, "TestBindingContract_Memory"), gt(pBinding, "TestBindingContract_File"), gt(pBinding, "TestBindingContract_Mongo")},
	"НФТ-3.2": {gt(pWorker, "TestReplicas_Memory"), gt(pWorker, "TestReplicas_File"), gt(pWorker, "TestReplicas_Mongo")},
	"НФТ-4.1": {gt(pWeeek, "TestGuardO4_OnlyTheThreePlacesImportTheIntegrationAndItImportsNothingUpward")},
	"НФТ-4.2": {gt(pWeeek, "TestGuardO4_OnlyTheThreePlacesImportTheIntegrationAndItImportsNothingUpward"), gt(pWeeek, "TestGuardO5_TheWordIsOnlyInTheClosedListOfPlaces")},
	"НФТ-5.1": {gt(pReconcile, "TestPass_429WithRetryAfterPausesUntilTheHintAndKeepsTheBindingOn"), gt(pWorker, "TestReplicas_Memory")},
	"НФТ-5.2": {gt(pReconcile, "TestPass_503IsWEEEKUnavailableAndDoesNotSuspend"), gt(pAPI, "TestR1_ABindingStoreThatFails")},
	"НФТ-6.1": {gt(pWorker, "TestPassLines_MatchGoldenG1"), gt(pReconcile, "TestStats_MovedIsTheSumOfTheThreeKinds")},
	"НФТ-6.2": {gt(pWeeek, "TestGuardO6_TheIntegrationReachesTheTrackerOnlyThroughTheLog")},
	"НФТ-7.1": {gt(pWeeek, "TestLoadNFT7_AFirstPassOver1000OpenTasksWithoutCardsMakes13RequestsAndCreates1000Cards"), gt(pWeeek, "TestLoadNFT7_APassOver1000LinkedCardsWith100MovesMakes213Requests")},
}

// matrixReviewed are the rows whose proof is, besides a test, a review of the
// diff of the branch (guard О8): the tests of the GitHub sync are not edited
// and no code outside the integration branches on it. The review is the
// reviewer's, not an automatic check; the row's test covers the part that is
// automatic (the graph of imports and the closed list of the word).
var matrixReviewed = []string{"НФТ-4.1", "НФТ-4.2"}

// matrixShape is the number of statements of the acceptance lines per
// requirement, as the spec counts them: ФТ-N has so many rows, НФТ-N too.
var matrixShape = map[string]int{
	"ФТ-1": 2, "ФТ-2": 3, "ФТ-3": 4, "ФТ-4": 2, "ФТ-5": 3, "ФТ-6": 2, "ФТ-7": 5, "ФТ-8": 3, "ФТ-9": 2, "ФТ-10": 2,
	"ФТ-11": 4, "ФТ-12": 3, "ФТ-13": 2, "ФТ-14": 3, "ФТ-15": 4, "ФТ-16": 2, "ФТ-17": 3, "ФТ-18": 3, "ФТ-19": 5,
	"НФТ-1": 2, "НФТ-2": 3, "НФТ-3": 2, "НФТ-4": 2, "НФТ-5": 2, "НФТ-6": 2, "НФТ-7": 1,
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test")
		}
		dir = parent
	}
}

// goTests lists the Test functions of the test files of a directory.
func goTests(t *testing.T, dir string) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	out := map[string]bool{}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", e.Name(), err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
				out[fn.Name.Name] = true
			}
		}
	}
	return out
}

func TestMatrix_EveryRowNamesAnExistingTest(t *testing.T) {
	root := repoRoot(t)

	// The matrix has exactly the rows of the acceptance lines.
	want := map[string]bool{}
	total := 0
	for req, n := range matrixShape {
		for i := 1; i <= n; i++ {
			want[req+"."+strconv.Itoa(i)] = true
			total++
		}
	}
	if total != 71 {
		t.Fatalf("the shape lists %d rows, the matrix has 57 rows of ФТ and 14 of НФТ", total)
	}
	for id := range want {
		if len(matrixRows[id]) == 0 {
			t.Errorf("row %s has no test", id)
		}
	}
	for id := range matrixRows {
		if !want[id] {
			t.Errorf("row %s is not a row of the matrix", id)
		}
	}
	for _, id := range matrixReviewed {
		if _, ok := matrixRows[id]; !ok {
			t.Errorf("the reviewed row %s is not in the matrix", id)
		}
	}

	cache := map[string]map[string]bool{}
	ids := make([]string, 0, len(matrixRows))
	for id := range matrixRows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		for _, m := range matrixRows[id] {
			path := filepath.Join(root, filepath.FromSlash(m.pkg))
			if strings.HasSuffix(m.pkg, ".ts") || strings.HasSuffix(m.pkg, ".tsx") {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Errorf("row %s names the studio test file %s, which cannot be read: %v", id, m.pkg, err)
					continue
				}
				if !strings.Contains(string(raw), m.name) {
					t.Errorf("row %s names the studio test %q, which %s does not contain", id, m.name, m.pkg)
				}
				continue
			}
			names, ok := cache[m.pkg]
			if !ok {
				names = goTests(t, path)
				cache[m.pkg] = names
			}
			if !names[m.name] {
				t.Errorf("row %s names %s.%s, which does not exist", id, m.pkg, m.name)
			}
		}
	}
}

// The check sees what it is meant to see: a row without a test, a name that
// does not exist.
func TestMatrix_TheCheckSeesAMissingTest(t *testing.T) {
	root := repoRoot(t)
	names := goTests(t, filepath.Join(root, pReconcile))
	if !names["TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard"] {
		t.Fatal("the scan does not see a test that exists")
	}
	if names["TestThatNobodyWrote"] {
		t.Fatal("the scan invents a test")
	}
}
