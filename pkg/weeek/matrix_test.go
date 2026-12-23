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

// The traceability matrix of the sync of a WEEEK project (testing spec,
// "Матрица прослеживаемости"): every statement of an acceptance line has a
// test, and a row that names a test that does not exist is a defect of the
// matrix, not a debt. This file is the matrix in the form a test can check:
// each row names the tests that prove it, and the test below fails when a named
// test is gone (renamed, deleted) or a row of the matrix has none. The rows are
// those of the second version of the sync, which replaced the matrix of the
// first one.
//
// It proves that the named tests EXIST, not that they pass: the layers run in
// their own jobs (`task test`, `task test:race`, `mongo-conformance`,
// `studio:test`).
//
// Rows whose proof includes a review of the diff (О8, О11) say so in
// matrixReviewed; the matrix check does not hide them.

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
	pFake      = "pkg/weeek/weeektest"
	pServer    = "pkg/server"
	pCmd       = "cmd/iterion"
	pLink      = "pkg/dispatcher/boardmongo"

	sScreen = "studio/src/views/Board/weeek/SettingsSection.test.tsx"
)

// The tests that stand in many rows.
const (
	tFresh      = "TestR6_AFreshBindingIsTheTokenTheProjectAndTheDefaults"
	tExamples   = "TestProjectImport_TheExamplesOfTheRulesAndTheFilter"
	tFilter     = "TestProjectImport_TheAssigneeFilter"
	tBothWays   = "TestComments_BothDirectionsCarryOnceAndThenNothing"
	tService    = "TestComments_OldServiceAndCopiedCommentsStayWhereTheyAre"
	tReads      = "TestComments_TheReadsOfAPassOverAProjectOfManyTasks"
	tUnread     = "TestOutcome_ABoardThatCannotBeReadMakesThePassPartialAndTheNextPassReadsIt"
	tO3         = "TestGuardO3_AHundredPassesOverTagsAndCommentsAtRestWriteNothing"
	tLoad       = "TestLoadNFT6_APassOfTheBudgetSetWith50msPerRequestMakes1063ReadsWithin120Seconds"
	tEmptyMap   = "TestStatusNames_AnEmptyMapMovesNothingAndTheSwitchesStillAct"
	tNoRules    = "TestProjectImport_NoRulesCreateNoCardAndLeaveTheLinkedOnes"
	tRename     = "TestProjectImport_ARenamedColumnDegradesItsRowsUntilTheNameIsBack"
	tFollowed   = "TestStatusNames_ATaskThatLeftItsBoardIsFollowedOnTheNewOneByItsOneCard"
	tAbsentPair = "TestLabels_APairAbsentOnBothSidesWritesNothingAndCreatesNoTag"
)

// matrixRows is the matrix: the id of a row, and the tests that prove it. A
// test that proves several rows stands in each of them.
var matrixRows = map[string][]matrixTest{
	"ФТ-1.1": {gt(pAPI, tFresh), gt(pAPI, "TestRest_NoKeyOfTheV1BindingAndNoCacheOfTheNames")},
	"ФТ-1.2": {gt(pReconcile, "TestProjectImport_ABoardThatAppearsIsImportedWithoutAChangeOfTheSettings")},

	"ФТ-2.1": {gt(pReconcile, tExamples)},
	"ФТ-2.2": {gt(pReconcile, "TestColumnKey_BugsInThreeSpellingsIsOneNameByTheRuleOfTheStore"), gt(pReconcile, tExamples)},
	"ФТ-2.3": {gt(pReconcile, "TestProjectImport_TheOrderOfTheRulesDecides"), gt(pReconcile, "TestFirstRule_AndTheBoardByThePlaces")},
	"ФТ-2.4": {gt(pReconcile, tExamples)},
	"ФТ-2.5": {gt(pReconcile, tNoRules)},
	"ФТ-2.6": {gt(pBinding, "TestBindingContract_Memory"), gt(sScreen, "ФТ-2.6: a second rule for the same column")},
	"ФТ-2.7": {gt(pReconcile, tExamples), gt(pReconcile, "TestImport_APassOverAnUnchangedStateWritesNothingAnywhere")},

	"ФТ-3.1": {gt(pAPI, tFresh), gt(pAPI, "TestR6_TheOwnerOfTheTokenIsSubstitutedOnlyWhenTheBodyNamesNoList"), gt(pAPI, "TestSave_TheCacheOfTheNamesOfTheParticipants")},
	"ФТ-3.2": {gt(pReconcile, tFilter), gt(pReconcile, "TestPassesFilter_TheTableOfTheAssigneeFilter")},
	"ФТ-3.3": {gt(pReconcile, tFilter)},
	"ФТ-3.4": {gt(pReconcile, tFilter)},
	"ФТ-3.5": {gt(sScreen, "ФТ-3.5: a new binding has the filter on")},

	"ФТ-4.1": {gt(pReconcile, tExamples)},
	"ФТ-4.2": {gt(pReconcile, tExamples)},

	"ФТ-5.1": {gt(pReconcile, "TestStatusNames_ATaskOnTwoBoardsIsMovedOnlyOnItsOwnBoard")},
	"ФТ-5.2": {gt(pReconcile, tFollowed)},
	"ФТ-5.3": {gt(pReconcile, "TestStatusNames_ADuplicateNameSkipsTheMoveUnlessTheTaskAlreadyLiesInOne"), gt(sScreen, "ФТ-5.3: warns of two columns of one name")},
	"ФТ-5.4": {gt(pReconcile, "TestStatusNames_ATaskOnTwoBoardsIsMovedOnlyOnItsOwnBoard"), gt(pReconcile, "TestStageB_ACardMovedInIterionPutsTheTaskInTheColumnOfItsStateWithOneConfirmingRead")},
	"ФТ-5.5": {gt(pReconcile, "TestStatus_S5_ATaskMovedIsCarriedToTheCardWithTheReasonWeeekMoved")},
	"ФТ-5.6": {gt(pReconcile, "TestStatusNames_ABoardWithoutTheColumnSkipsTheMoveUntilTheColumnAppears"), gt(sScreen, "ФТ-5.6: a row whose column a board has not")},
	"ФТ-5.7": {gt(pReconcile, "TestStatusNames_ABoardWithoutTheColumnSkipsTheMoveUntilTheColumnAppears")},
	"ФТ-5.8": {gt(pReconcile, tEmptyMap)},

	"ФТ-6.1": {gt(pReconcile, "TestStatusNames_WithTheFlagSwitchOffNeitherDoneNorAReopenWritesTheFlag")},
	"ФТ-6.2": {gt(pReconcile, "TestStageB_AColumnAndTheFlagOfDoneAreWrittenColumnFirstAndTheFlagLast"), gt(pReconcile, "TestStageB_AReopenedCardClearsTheFlagFirstAndMovesTheColumnLast")},
	"ФТ-6.3": {gt(pReconcile, tO3), gt(pReconcile, "TestPlan_AfterAnItemIsCarriedOutTheNextPlanOfTheSameCardWritesNothing")},
	"ФТ-6.4": {gt(pAPI, tFresh)},

	"ФТ-7.1": {gt(pReconcile, "TestStatusNames_ACompletedTaskClosesOnlyACardNotInWorkAndOnlyWithTheSwitchOn"), gt(pReconcile, "TestPlan_S1_ForcedDoneOfEachStateNotInWorkWhenTheTaskIsCompleted")},
	"ФТ-7.2": {gt(pReconcile, "TestStatusNames_ACompletedTaskClosesOnlyACardNotInWorkAndOnlyWithTheSwitchOn")},
	"ФТ-7.3": {gt(pReconcile, "TestStatus_S1_TheStatesInWorkAreNotClosed"), gt(pReconcile, "TestPlan_S1_TheStatesInWorkAreNotClosed")},
	"ФТ-7.4": {gt(pAPI, tFresh)},

	"ФТ-8.1": {gt(pReconcile, "TestPlan_S13_TheNewerMoveWins_TheCardWhenItIsLater"), gt(pReconcile, "TestPlan_S13_TheNewerMoveWins_WEEEKWhenItIsLater"), gt(pReconcile, "TestPlan_S6_ATaskMovedOutOfDoneDoesNotReopenTheCardAndIsAlignedBack")},

	"ФТ-9.1": {gt(pReconcile, "TestLabels_TagsAndLabelsOfNoRowStayWhateverThePasses")},
	"ФТ-9.2": {gt(pReconcile, "TestLabels_AnEmptyMapReadsNoTagsAndWritesNothing")},

	"ФТ-10.1": {gt(pReconcile, "TestLabels_ACardStartsWithTheLabelsOfItsMappedTagsInTheOrderOfTheMap")},

	"ФТ-11.1": {gt(pReconcile, "TestLabels_ATagAddedInWeeekBecomesALabelByOneWrite")},
	"ФТ-11.2": {gt(pReconcile, "TestLabels_ALabelTakenOffInIterionTakesTheTagOffTheTask")},
	"ФТ-11.3": {gt(pReconcile, "TestLabels_WhenBothSidesMovedApartWeeekWinsWithTheWholeSet")},
	"ФТ-11.4": {gt(pReconcile, "TestLabels_ASecondAndAHundredthPassOverTwoBoardsWriteNothing"), gt(pReconcile, tO3)},

	"ФТ-12.1": {gt(pReconcile, tAbsentPair)},
	"ФТ-12.2": {gt(pReconcile, "TestLabels_TagsAndLabelsOfNoRowStayWhateverThePasses")},
	"ФТ-12.3": {gt(pReconcile, tAbsentPair), gt(pFake, "TestServerJournalV2_TheGuardSeesACreationOfATagAndOtherCallsOutsideTheTable"), gt(pFake, "TestServerJournalV2_TheWatchdogFindsEachKindOfViolation")},

	"ФТ-13.1": {gt(pAPI, tFresh)},
	"ФТ-13.2": {gt(pReconcile, "TestComments_WithBothDirectionsOffNothingIsReadAndTheCursorIsCleared")},
	"ФТ-13.3": {gt(pReconcile, "TestComments_TheDirectionFromWeeekAloneSendsNothing")},
	"ФТ-13.4": {gt(pReconcile, "TestComments_TheDirectionIntoWeeekAloneReadsOnlyTasksWithSomethingToSend")},

	"ФТ-14.1": {gt(pReconcile, tService)},
	"ФТ-14.2": {gt(pReconcile, tService)},
	"ФТ-14.3": {gt(pReconcile, tService)},
	"ФТ-14.4": {gt(pReconcile, "TestComments_ANewCardIsCreatedWithTheCopiesAndTheirPairs")},
	"ФТ-14.5": {gt(pReconcile, "TestComments_EditsAndDeletionsInWeeekAreNotCarried")},
	"ФТ-14.6": {gt(pReconcile, tBothWays)},

	"ФТ-15.1": {gt(pReconcile, tBothWays)},
	"ФТ-15.2": {gt(pReconcile, tBothWays)},
	"ФТ-15.3": {gt(pReconcile, tBothWays), gt(pReconcile, tO3)},

	"ФТ-16.1": {gt(pReconcile, "TestCommentText_ThePrefixOfTheTemplateGoesBeforeTheUnchangedBody"), gt(pReconcile, tService)},
	"ФТ-16.2": {gt(pReconcile, tBothWays), gt(pReconcile, "TestComments_ALostAnswerIsRecognisedInAChangedFormUnderAnotherTemplate")},

	"ФТ-17.1": {gt(pReconcile, "TestCommentText_TheSignatureNamesTheAuthorFromTheCacheOfMembers"), gt(pAPI, "TestSave_TheCacheOfTheNamesOfTheParticipants"), gt(pReconcile, "TestGuardO9_TheCacheOfTheNamesReachesNeitherTheLogNorAnotherPlaceOfTheBoard")},
	"ФТ-17.2": {gt(pReconcile, tBothWays)},

	"ФТ-18.1": {gt(pWeeek, "TestService_NoBindingForTenMinutesMakesNoClientAndNoCall"), gt(pWeeek, "TestService_RollbackAndReturnContinueFromTheAgreedValuesOfTheLinks"), gt(pReconcile, "TestImport_DeletedAndVanishedTasksLeaveTheirCardsAloneAndAReturnedTaskIsNotDuplicated"), gt(pReconcile, "TestBlockers_TheExampleOfTheAcceptance"), gt(pServer, "TestCoexistence_FT23_AMoveInWEEEKReachesTheGitHubBoardAndAMoveOnGitHubReachesWEEEK")},
	"ФТ-18.2": {gt(pReconcile, "TestProjectImport_ARenameOfTheTaskAfterTheCreationDoesNotTouchTheCard")},

	"ФТ-19.1": {gt(pBinding, "TestBindingContract_File"), gt(pBinding, "TestBindingContract_Mongo"), gt(pBinding, "TestRawKeys_FindAPlantedV1Key")},
	"ФТ-19.2": {gt(pAPI, "TestRest_NoKeyOfTheV1BindingAndNoCacheOfTheNames"), gt(pAPI, "TestAnswerBodies_MatchGoldenG3")},
	"ФТ-19.3": {gt(pCmd, "TestWeeekCLI_HelpOfBothBranchesNamesNoFlagOrKeyOfTheFirstFormat")},
	"ФТ-19.4": {gt(pAPI, "TestCardRest_TheLinkKeepsItsBoardAndColumnAndIsReadOnly")},
	"ФТ-19.5": {gt(pBinding, "TestFileStore_Version1FileIsRefusedUntouched")},

	"ФТ-20.1": {gt(pReconcile, tExamples)},
	"ФТ-20.2": {gt(pReconcile, tExamples), gt(pReconcile, tFilter)},
	"ФТ-20.3": {gt(pReconcile, tNoRules), gt(pReconcile, tEmptyMap), gt(pReconcile, "TestLabels_AnEmptyMapReadsNoTagsAndWritesNothing")},
	"ФТ-20.4": {gt(pReconcile, tAbsentPair), gt(pReconcile, "TestLabels_ADeletedTagLeavesTheLabelAndTheOtherRowsWork")},
	"ФТ-20.5": {gt(pReconcile, tBothWays)},
	"ФТ-20.6": {gt(pReconcile, tRename), gt(sScreen, "ФТ-20.6: a renamed column leaves its rows marked")},
	"ФТ-20.7": {gt(pReconcile, tRename)},
	"ФТ-20.8": {gt(pWeeek, "TestMatrix_EveryRowNamesAnExistingTest")},

	"ФТ-21.1": {gt(pReconcile, tFollowed), gt(pReconcile, "TestImport_ATaskOnTwoBoardsKeepsOneCardAndAMoveBetweenBoardsMakesNoDuplicates")},
	"ФТ-21.2": {gt(pReconcile, "TestProjectImport_ATaskOnTwoBoardsOrMovedToAnotherOneHasOneCard")},

	"НФТ-1.1": {gt(pReconcile, tReads)},
	"НФТ-1.2": {gt(pReconcile, tReads)},
	"НФТ-1.3": {gt(pReconcile, "TestComments_WithBothDirectionsOffNothingIsReadAndTheCursorIsCleared")},
	"НФТ-1.4": {gt(pWeeek, tLoad)},

	"НФТ-2.1": {gt(pReconcile, tO3), gt(pReconcile, "TestGuardO3_AHundredPassesOverAnUnchangedStateWriteNothingToEitherBoard")},

	"НФТ-3.1": {gt(pReconcile, "TestComments_ALostAnswerIsRecognisedAndNothingIsSentAgain")},
	"НФТ-3.2": {gt(pReconcile, "TestComments_PairsThatWereNotWrittenAreRestoredWithoutASecondCopy"), gt(pWorker, "TestReplicasV2_Memory"), gt(pWorker, "TestReplicasV2_File"), gt(pWorker, "TestReplicasV2_Mongo")},
	"НФТ-3.3": {gt(pReconcile, "TestLabels_AStopBetweenTheLabelsAndTheBaseIsFinishedWithoutASecondWrite"), gt(pReconcile, "TestLabels_ALostAnswerOfTheTagWriteDoesNotWriteTheTagAgain")},

	"НФТ-4.1": {gt(pReconcile, "TestOutcome_429OnAnyReadStopsTheRequestsAndPausesUntilTheHint"), gt(pReconcile, "TestLabels_A429OnTheTagsStopsThePassAndAdvancesNothing"), gt(pReconcile, "TestComments_ATooManyRequestsAnswerKeepsTheCursorOnTheTask"), gt(pWorker, "TestReplicasV2_Memory")},
	"НФТ-4.2": {gt(pReconcile, "TestPass_429WithRetryAfterPausesUntilTheHintAndKeepsTheBindingOn"), gt(pAPI, "TestStateDocuments_MatchGoldenG2")},
	"НФТ-4.3": {gt(pReconcile, "TestImport_AFailureOfAnyPageCreatesNoCardAndThePassAfterItCreatesAll"), gt(pReconcile, "TestLabels_WithoutTheTagsNothingIsDecided")},

	"НФТ-5.1": {gt(pBinding, "TestBindingContract_File"), gt(pBinding, "TestBindingContract_Mongo"), gt(pBinding, "TestBindingMongo_V2TypesAndForeignFieldsInTheDocument"), gt(pLink, "TestNativeStore_BoardLinkListsConformance"), gt(pLink, "TestMongoStore_BoardLinkListsConformance")},
	"НФТ-5.2": {gt(pServer, "TestGuardO2_TheTokenIsFoundNowhereAfterTheWholeScenario")},
	"НФТ-5.3": {gt(pServer, "TestCoexistence_FT23_AMoveInWEEEKReachesTheGitHubBoardAndAMoveOnGitHubReachesWEEEK"), gt(pWeeek, "TestGuardO4_OnlyTheThreePlacesImportTheIntegrationAndItImportsNothingUpward")},

	"НФТ-6.1": {gt(pWeeek, tLoad)},
	"НФТ-6.2": {gt(pWeeek, tLoad), gt(pWeeek, "TestLoadNFT6_ThePageBoundarySetStaysWithin1093Reads")},
	"НФТ-6.3": {gt(pWeeek, tLoad)},
	"НФТ-6.4": {gt(pWorker, "TestReplicasV2_Memory"), gt(pWorker, "TestReplicasV2_File"), gt(pWorker, "TestReplicasV2_Mongo")},

	"НФТ-7.1": {gt(pReconcile, tUnread)},
	"НФТ-7.2": {gt(pReconcile, tUnread)},
	"НФТ-7.3": {gt(pReconcile, "TestComments_AFailedCreationOfOneTaskLeavesTheOthersGoing"), gt(pReconcile, "TestComments_ALostAnswerIsRecognisedAndNothingIsSentAgain")},
	"НФТ-7.4": {gt(pReconcile, "TestOutcome_401OnAnyRequestSuspendsWithTheTokenReason")},
}

// matrixReviewed are the rows whose proof is, besides a test, a review of the
// diff of the branch: the tests of the GitHub sync are not edited (guard О8)
// and the scenarios of the first version for the statuses and the closing of
// cards are not weakened by the move to the names of columns (guard О11). The
// review is the reviewer's, not an automatic check.
var matrixReviewed = []string{"ФТ-8.1", "ФТ-18.1", "НФТ-5.3"}

// matrixShape is the number of statements of the acceptance lines per
// requirement, as the spec counts them: ФТ-N has so many rows, НФТ-N too.
var matrixShape = map[string]int{
	"ФТ-1": 2, "ФТ-2": 7, "ФТ-3": 5, "ФТ-4": 2, "ФТ-5": 8, "ФТ-6": 4, "ФТ-7": 4, "ФТ-8": 1, "ФТ-9": 2, "ФТ-10": 1,
	"ФТ-11": 4, "ФТ-12": 3, "ФТ-13": 4, "ФТ-14": 6, "ФТ-15": 3, "ФТ-16": 2, "ФТ-17": 2, "ФТ-18": 2, "ФТ-19": 5,
	"ФТ-20": 8, "ФТ-21": 2,
	"НФТ-1": 4, "НФТ-2": 1, "НФТ-3": 3, "НФТ-4": 3, "НФТ-5": 3, "НФТ-6": 4, "НФТ-7": 4,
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
	if total != 99 {
		t.Fatalf("the shape lists %d rows, the matrix has 77 rows of ФТ and 22 of НФТ", total)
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
