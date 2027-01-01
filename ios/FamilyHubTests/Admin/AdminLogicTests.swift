import Foundation
import HubKit
import Testing
@testable import FamilyHub

/// The rules of the Управление screens that are not drawing.
@Suite("Admin logic")
struct AdminLogicTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    // MARK: Alerts

    @Test func alertsOfAModuleSplitIntoTheWholeAndItsFamilies() {
        let alerts = [ModuleAlert(module: "school", account: "acc_b", since: now),
                      ModuleAlert(module: "school", account: "acc_a", since: now),
                      ModuleAlert(module: "photos", since: now),
                      ModuleAlert(module: "school", since: now)]
        let school = ModuleAlerts.of(alerts, module: "school")
        #expect(school.whole?.module == "school")
        #expect(school.accounts.map(\.account) == ["acc_a", "acc_b"])
        #expect(ModuleAlerts.of(alerts, module: "photos").accounts.isEmpty)
        #expect(ModuleAlerts.of(alerts, module: "hello").isEmpty)
    }

    @Test func theTabBadgeCountsFailedModulesAndAlerts() {
        let failed = AdminModule(id: "a", name: "A", version: "1", repo: "r", path: "", commit: "c", state: .failed,
                                 deployedAt: now, visibility: Visibility(all: true), enabledIn: 0)
        var running = failed
        running.state = .running
        #expect(ActiveHub.Badges.admin([failed, running], alerts: [ModuleAlert(module: "a", since: now)]) == 2)
    }

    // MARK: Releases

    private func release(_ state: ReleaseState, update: Bool, installed: ReleaseRef, latest: ReleaseRef?) -> ModuleRelease {
        ModuleRelease(module: "school", state: state, update: update, installed: installed, latest: latest)
    }

    @Test func theUpdateRowFollowsTheReleaseCheck() {
        let installed = ReleaseRef(commit: String(repeating: "a", count: 40), tag: "v1.0.0")
        let latest = ReleaseRef(commit: String(repeating: "b", count: 40), tag: "v1.1.0", url: "https://example.com/r")
        #expect(UpdateLook(nil) == .plain)
        #expect(UpdateLook(release(.unknown, update: false, installed: installed, latest: nil)) == .plain)
        #expect(UpdateLook(release(.update, update: true, installed: installed, latest: latest))
            == .update(from: "v1.0.0", to: "v1.1.0"))
        #expect(UpdateLook(release(.latest, update: false, installed: installed, latest: installed))
            == .latest(tag: "v1.0.0", commit: "aaaaaaa"))
        #expect(webURL("https://example.com/r") != nil && webURL("javascript:alert(1)") == nil)
        // An untagged version is named by its commit.
        let odd = ReleaseRef(commit: String(repeating: "c", count: 40), url: "javascript:alert(1)")
        #expect(UpdateLook(release(.update, update: true, installed: ReleaseRef(commit: String(repeating: "d", count: 40)), latest: odd))
            == .update(from: "ddddddd", to: "ccccccc"))
    }

    @Test func anUpdatePlansTheTagOrTheBranch() {
        let tagged = release(.update, update: true, installed: ReleaseRef(commit: "a"), latest: ReleaseRef(commit: "b", tag: "v2.0.0"))
        let branch = release(.noReleases, update: true, installed: ReleaseRef(commit: "a"), latest: ReleaseRef(commit: "b", branch: "main"))
        #expect(updateRef(tagged) == "v2.0.0")
        #expect(updateRef(branch) == "main")
        #expect(updateRef(release(.unknown, update: false, installed: ReleaseRef(commit: "a"), latest: nil)) == nil)
        #expect(updateRef(nil) == nil)
    }

    @Test func aPlanOfTheRunningCommitIsInstalledUnlessTheModuleRunsFromAFolder() {
        var module = AdminModule(id: "a", name: "A", version: "1", repo: "r", path: "", commit: "abc", state: .running,
                                 deployedAt: now, visibility: Visibility(all: true), enabledIn: 0)
        #expect(planIsInstalled(commit: "abc", module: module))
        #expect(!planIsInstalled(commit: "abd", module: module))
        #expect(!planIsInstalled(commit: "", module: module))
        #expect(!planIsInstalled(commit: "abc", module: nil))
        module.path = "app"
        #expect(!planIsInstalled(commit: "abc", module: module))
    }

    @Test func commitsAreAbbreviatedTheWebsWay() {
        let commit = "0123456789abcdef0123456789abcdef01234567"
        #expect(abbrevCommit(commit) == "0123456")
        #expect(shortCommit(commit) == "0123456789ab")
    }

    // MARK: Repositories

    @Test(arguments: [("owner/repo", "github.com/owner/repo"), ("github.com/owner/repo", "github.com/owner/repo"),
                      ("https://github.com/owner/repo.git", "github.com/owner/repo"), ("  owner/re.po/ ", "github.com/owner/re.po"),
                      ("https://github.com/owner/repo/", "github.com/owner/repo")])
    func aRepoIsWrittenInTheDeployersForm(raw: String, expected: String) {
        #expect(RepoInput.normalize(raw) == expected)
    }

    @Test(arguments: ["", "owner", "owner/repo/extra", "http://example.com/owner/repo", "owner/re po", "https://gitlab.com/a/b"])
    func aRepoThatIsNotGitHubIsRefused(raw: String) {
        #expect(RepoInput.normalize(raw) == nil)
    }

    @Test func onlyAGitHubRepoHasAPage() {
        #expect(RepoInput.githubURL("github.com/example/school-module")?.absoluteString == "https://github.com/example/school-module")
        #expect(RepoInput.githubURL("gitlab.com/example/x") == nil)
        #expect(RepoInput.githubURL("github.com/example/x/y") == nil)
    }

    // MARK: Jobs

    private func job(_ state: JobState, _ steps: [(String, JobState)]) -> Job {
        Job(id: "job_1", module: "school", kind: "deploy", state: state,
            steps: steps.map { JobStep(name: $0.0, state: $0.1) }, startedAt: now)
    }

    @Test func aRunningJobRunsItsFirstPendingStepWhenNoneSaysRunning() {
        let rows = job(.running, [("fetch", .succeeded), ("build", .queued), ("swap", .queued)]).stepRows
        #expect(rows.map(\.look) == [.done, .running, .pending])
    }

    @Test func aJobThatWaitsInLineSaysSoInItsFirstStepAndHasNoOtherRow() {
        let steps: [(String, JobState)] = [("fetch", .queued), ("build", .queued)]
        let waiting = job(.queued, steps).stepRows
        #expect(waiting.map(\.waitsInLine) == [true, false])
        let running = job(.running, steps).stepRows
        #expect(!running.contains { $0.waitsInLine } && running.map(\.id) == waiting.map(\.id))
        #expect(job(.queued, []).stepRows.isEmpty)
    }

    @Test func aFailedJobFailsAtItsFirstUnfinishedStepAndLeavesTheRestPending() {
        let rows = job(.failed, [("fetch", .succeeded), ("build", .queued), ("swap", .queued)]).stepRows
        #expect(rows.map(\.look) == [.done, .failed, .pending])
        let named = job(.failed, [("fetch", .succeeded), ("build", .succeeded), ("swap", .failed)]).stepRows
        #expect(named.map(\.look) == [.done, .done, .failed])
    }

    @Test func aSucceededJobIsDoneAndFreeFormStepWordsCountAsDone() {
        #expect(job(.succeeded, [("fetch", .queued), ("build", .running)]).stepRows.map(\.look) == [.done, .done])
        #expect(job(.running, [("a", .other("skipped")), ("b", .other("ok")), ("c", .other("weird"))]).stepRows.map(\.look)
            == [.done, .done, .running])
    }

    @Test func stepNamesAreWordsOrHumanised() {
        #expect(humanStepName("fetch") == "Fetching the code")
        #expect(humanStepName("pull_images") == "Pull images")
        #expect(humanStepName("wait-for-db") == "Wait for db")
        #expect(JobKind("nonsense") == .deploy)
    }

    // MARK: State, allowlist

    @Test func aModuleIsRunningWhileItRunsOrDeploys() {
        #expect(ModuleState.running.isRunning && ModuleState.deploying.isRunning)
        #expect(!ModuleState.stopped.isRunning && !ModuleState.failed.isRunning)
    }

    @Test func anAllowlistEntryHasItsRefsAndAWildcardMark() {
        let plain = AllowEntry("github.com/example/hello")
        #expect(plain.repo == "github.com/example/hello" && plain.refs.isEmpty && !plain.wildcard)
        let refs = AllowEntry("github.com/example/school@main, stable")
        #expect(refs.refs == ["main", "stable"])
        #expect(AllowEntry("github.com/example/*@main").wildcard)
    }

    @Test func aNameIsQuotedInTheLanguagesOwnQuotes() {
        #expect(quoted("School", locale: Locale(identifier: "en")) == "“School”")
        #expect(quoted("Школа", locale: Locale(identifier: "ru")) == "«Школа»")
        #expect(quoted("Schule", locale: Locale(identifier: "de")) == "„Schule“")
        #expect(quoted("مدرسة", locale: Locale(identifier: "ar_AE")) == "«مدرسة»")
        #expect(quoted("Escola", locale: Locale(identifier: "pt_BR")) == "“Escola”")
        #expect(quoted("Escola", locale: Locale(identifier: "pt_PT")) == "«Escola»")
        #expect(quoted("学校", locale: Locale(identifier: "zh_CN")) == "“学校”")
        #expect(quoted("學校", locale: Locale(identifier: "zh_TW")) == "「學校」")
        #expect(quoted("Okul", locale: Locale(identifier: "tr_TR")) == "“Okul”")
    }

    @Test func aSecretNameIsCapitalsDigitsAndUnderscoresButNeverTheHubsOwn() {
        #expect(SecretName.isValid("API_TOKEN") && SecretName.isValid("A1"))
        #expect(!SecretName.isValid("api") && !SecretName.isValid("1A") && !SecretName.isValid("A-B"))
        #expect(!SecretName.isValid("HUB_KEK") && !SecretName.isValid("HUB_DB_URL"))
        #expect(!SecretName.isValid(String(repeating: "A", count: 65)))
    }
}
