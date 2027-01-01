import CryptoKit
import Foundation

/// What the fake's batch route answers (SPEC-API §5).
public enum BatchFixture: Sendable, Hashable {
    /// Each row's page, `same`, `gone`, or `error` for `failingPages`.
    case pages
    /// `429 rate_limited` with `Retry-After: 2`.
    case rateLimited
    /// `404 not_found`: the module is not there for the person.
    case notFound
}

// «Screen = one frame» on the fake hub (SPEC-API §5): revs (the first 22 characters of the base64url SHA-256 of the
// document's bytes) and 304s on the tab and a page, the batch route, and the row's page in an action's or a form's
// answer. With `Conditions.screenFrames` off it is an older hub: no revs, no batch, no page in answers.
extension FakeHub {
    /// A document's rev: the same bytes give the same rev.
    nonisolated static func rev(_ value: some Encodable) -> String {
        let data = (try? HubJSON.encoder().encode(value)) ?? Data()
        let b64 = Data(SHA256.hash(data: data)).base64EncodedString()
            .replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_")
        return String(b64.prefix(22))
    }

    /// The reads the hub answered, in order: `tab`, `page <section>/<row>`, `pages <n>` (tests count them).
    public func readLog() -> [String] { db.push.reads }

    /// Page reads (single and batch) wait this long on top of the hub's latency.
    public func setPageLatency(_ latency: Duration) { db.push.pageLatency = latency }

    /// These rows' batch entries fail with `upstream`.
    public func failPages(_ keys: Set<String>) { db.push.failingPages = keys }

    /// Changes what the batch route and the answers do.
    public func setFrames(batch: BatchFixture? = nil, actionPage: Bool? = nil) {
        if let batch { conditions.batch = batch }
        if let actionPage { conditions.actionPage = actionPage }
    }

    public func tab(moduleID: String, language: String, rev: String?) async throws -> Revised<TabDocument> {
        let doc = try await tab(moduleID: moduleID, language: language)
        db.push.reads.append("tab")
        guard conditions.screenFrames else { return .fresh(doc, rev: nil) }
        let now = Self.rev(doc)
        return now == rev ? .same(rev: now) : .fresh(doc, rev: now)
    }

    public func tabPage(moduleID: String, language: String, section: String, row: String, rev: String?) async throws
        -> Revised<TabPage> {
        let page = try await tabPage(moduleID: moduleID, language: language, section: section, row: row)
        db.push.reads.append("page \(section)/\(row)")
        guard conditions.screenFrames else { return .fresh(page, rev: nil) }
        let now = Self.rev(page)
        return now == rev ? .same(rev: now) : .fresh(page, rev: now)
    }

    public func tabPages(moduleID: String, language: String, rows: [PageRequest]) async throws -> [PageEntry] {
        guard conditions.screenFrames else { throw fail(404, "not_found", "not found") }
        try await gate()
        guard (1...HubClient.batchRows).contains(rows.count),
              Set(rows.map { "\($0.section)/\($0.row)" }).count == rows.count
        else { throw fail(400, "invalid", "1 to 20 distinct rows") }
        switch conditions.batch {
        case .rateLimited:
            throw HubError(code: .rateLimited, status: 429, message: "slow down", retryAfter: 2)
        case .notFound:
            throw fail(404, "not_found", "not found")
        case .pages:
            break
        }
        let v = try viewer()
        _ = try tabModule(v, moduleID)
        if db.push.pageLatency > .zero { try await Task.sleep(for: db.push.pageLatency) }
        db.push.reads.append("pages \(rows.count)")
        var entries: [PageEntry] = []
        for request in rows {
            let key = "\(request.section)/\(request.row)"
            if db.push.failingPages.contains(key) {
                entries.append(PageEntry(section: request.section, row: request.row, status: .error("upstream")))
                continue
            }
            do {
                let page = try pageNow(moduleID: moduleID, section: request.section, row: request.row)
                let rev = Self.rev(page)
                entries.append(PageEntry(section: request.section, row: request.row, rev: rev,
                                         status: rev == request.rev ? .same : .page(page)))
            } catch let error as HubError where error.isGone {
                entries.append(PageEntry(section: request.section, row: request.row, status: .gone))
            } catch {
                entries.append(PageEntry(section: request.section, row: request.row, status: .error("upstream")))
            }
        }
        return entries
    }

    public func tabAction(moduleID: String, language: String, _ request: TabActionRequest, page: Bool) async throws
        -> TabActionResult {
        let result = try await tabAction(moduleID: moduleID, language: language, request)
        return await attach(result, moduleID: moduleID, language: language, section: request.section,
                            row: request.row, page: page)
    }

    public func submitForm(moduleID: String, formID: String, language: String, _ request: FormRequest, page: Bool)
        async throws -> TabActionResult {
        let result = try await submitForm(moduleID: moduleID, formID: formID, language: language, request)
        return await attach(result, moduleID: moduleID, language: language, section: request.section,
                            row: request.row, page: page)
    }

    /// The revs, and the row's page after the action when asked (SPEC-API §3).
    private func attach(_ result: TabActionResult, moduleID: String, language: String, section: String, row: String,
                        page: Bool) async -> TabActionResult {
        guard conditions.screenFrames else { return result }
        var result = result
        result.documentRev = result.document.map { Self.rev($0) }
        guard page, !row.isEmpty, conditions.actionPage else { return result }
        do {
            let fresh = try pageNow(moduleID: moduleID, section: section, row: row)
            result.page = fresh
            result.pageRev = Self.rev(fresh)
        } catch let error as HubError where error.isGone {
            result.pageGone = true
        } catch {}
        return result
    }
}
