import Foundation
@testable import HubKit
import Testing

/// The form routes of DESIGN.md §8.9 against a stub: method, path, query, headers and body, and the refusals.
@Suite("HubClient: module forms")
struct FormsClientTests {
    func client(answer: @escaping @Sendable (URLRequest, Data) -> StubURLProtocol.Outcome) throws
        -> (HubClient, RequestLog) {
        try PushTabsClientTests().client(answer: answer)
    }

    @Test func aFormIsReadWithItsOpenerInOrder() async throws {
        let (c, log) = try client { _, _ in .answer(.json(200, FormModelsTests.formJSON)) }
        let form = try await c.form(moduleID: "notes", formID: "site_login", language: "pt-BR",
                                    opener: TabActionRequest(section: "today", row: "r1", action: "edit"))
        #expect(form.fields.count == 4)
        let (r, _) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "GET", "/api/account/modules/notes/forms/site_login", write: false)
        #expect(r.url?.query == "lang=pt-BR&section=today&row=r1&action=edit")
    }

    @Test func aDocumentActionsFormSendsEmptyIDs() async throws {
        let (c, log) = try client { _, _ in .answer(.json(200, FormModelsTests.formJSON)) }
        _ = try await c.form(moduleID: "notes", formID: "site_login", language: "en", opener: .document("add"))
        let (r, _) = try #require(log.last)
        #expect(r.url?.query == "lang=en&section=&row=&action=add")
    }

    @Test func aFormIsSentWithItsValuesAndReadsTheAnswer() async throws {
        let (c, log) = try client { _, _ in
            .answer(.json(200, #"{"document":\#(PushTabsClientTests.document),"toast":"Added"}"#))
        }
        let request = FormRequest(values: ["site": "https://example.com", "when": "2026-12-12T09:00:00+01:00"],
                                  opener: .document("add"))
        let result = try await c.submitForm(moduleID: "notes", formID: "site_login", language: "ru", request)
        #expect(result.toast == "Added" && result.document?.title == "Notes")
        let (r, body) = try #require(log.last)
        PushTabsClientTests().expectSigned(r, "POST", "/api/account/modules/notes/forms/site_login", write: true)
        #expect(r.url?.query == "lang=ru")
        #expect(r.value(forHTTPHeaderField: "Content-Type") == "application/json")
        #expect(String(decoding: body, as: UTF8.self) ==
            #"{"action":"add","row":"","section":"","values":{"site":"https://example.com","when":"2026-12-12T09:00:00+01:00"}}"#)
    }

    @Test func aRefusedFormCarriesTheSentenceFieldAndCode() async throws {
        let (c, _) = try client { _, _ in
            .answer(.json(422, #"{"error":"form_refused","message":"The form expired. Send it again.","field":"password","code":"key_expired"}"#))
        }
        let err = await #expect(throws: HubError.self) {
            _ = try await c.submitForm(moduleID: "notes", formID: "f", language: "en",
                                       FormRequest(values: [:], opener: .document("add")))
        }
        #expect(err?.code == .formRefused && err?.status == 422)
        #expect(err?.refusal == "The form expired. Send it again.")
        #expect(err?.refusalField == "password" && err?.refusalCode == "key_expired")
    }

    @Test(arguments: [
        (400, #"{"error":"invalid","message":"bad"}"#, HubErrorCode.invalid),
        (403, #"{"error":"module_off","message":"off"}"#, .moduleOff),
        (404, #"{"error":"not_found","message":"no"}"#, .notFound),
        (429, #"{"error":"rate_limited","message":"slow"}"#, .rateLimited),
        (502, #"{"error":"upstream","module":"notes","reason":"form"}"#, .upstream),
    ])
    func aFormsFailuresMapAsTheHubsOtherRoutes(status: Int, body: String, code: HubErrorCode) async throws {
        let (c, _) = try client { _, _ in .answer(.json(status, body)) }
        let err = await #expect(throws: HubError.self) {
            _ = try await c.form(moduleID: "notes", formID: "f", language: "en", opener: .document("add"))
        }
        #expect(err?.code == code)
    }
}
