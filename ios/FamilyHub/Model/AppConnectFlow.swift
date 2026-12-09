import Foundation
import HubKit
import Observation

/// App connect (APPCONNECT.md §4): the hub's own page in the system sheet, the person's passkey there, a one-time code
/// back through the callback, exchanged with this run's PKCE verifier for a device link, which the app redeems with a
/// key of its own (no Face ID of its own for that one registration). Then the hub is adopted and signed in, as after
/// a device link.
@Observable
@MainActor
final class AppConnectFlow {
    enum Outcome: Equatable {
        /// The hub is saved, active and signed in.
        case connected
        /// The person cancelled on the page or closed the sheet, or the app already said why: go back quietly.
        case dropped
        /// Why it did not work (`startAgain` for an expired, used or foreign code).
        case problem(LinkProblem)
    }

    let origin: HubOrigin
    let document: DiscoveryDocument
    private let api: any HubAPI
    private weak var model: AppModel?
    /// The sheet is open or the code is being exchanged.
    private(set) var busy = false

    init(origin: HubOrigin, document: DiscoveryDocument, api: any HubAPI, model: AppModel) {
        self.origin = origin
        self.document = document
        self.api = api
        self.model = model
    }

    /// Opens the sheet on `/connect-app`, or on `/join` for a one-time link the app scanned or pasted, and runs the
    /// rest when the page approves.
    func run(joining link: HubLink? = nil) async -> Outcome {
        guard let model, !busy else { return .dropped }
        busy = true
        defer { busy = false }
        guard let pkce = try? AppConnectPKCE.make() else { return .problem(.startAgain) }
        let url = link.flatMap { AppConnect.sheetURL(joining: $0, pkce: pkce) } ?? AppConnect.sheetURL(hub: origin, pkce: pkce)
        let answer: URL
        do {
            answer = try await model.env.webSheet.open(url, callbackScheme: model.env.appScheme)
        } catch {
            return error == .closed ? .dropped : .problem(.startAgain)
        }
        // The state and the issuer are checked first: a callback that is not this run's, or that another hub's page
        // sent (the sheet can be bounced from the hub it opened to any other), gives nothing to use, and nothing
        // reaches the exchange.
        guard let callback = try? AppConnectCallback(url: answer, appScheme: model.env.appScheme,
                                                     expecting: pkce.state, issuer: origin)
        else { return .problem(.startAgain) }
        guard case .approved(let code, _) = callback else { return .dropped }
        return await redeem(code, pkce: pkce, model: model)
    }

    /// The exchange, then the device link: token info, `register/begin`, the app's key without a prompt,
    /// `register/finish` (header transport); the key is committed or discarded by the finish, as always.
    private func redeem(_ code: AppConnectCallback.Code, pkce: AppConnectPKCE, model: AppModel) async -> Outcome {
        var person: String?
        do {
            let grant = try await api.exchangeAppConnect(code: code.value, verifier: pkce.verifier)
            let info = try await api.tokenInfo(token: grant.token)
            guard info.kind == .device else { return .problem(.startAgain) }
            person = info.name
            let ceremony = try model.makeCeremony(origin: origin, document: document)
            let signedIn = try await SignInCoordinator.register(api: api, ceremony: ceremony, grant: grant)
            await model.adopt(signedIn, origin: origin, document: document, api: api, showsNotice: true)
            return .connected
        } catch PasskeyError.alreadyRegistered {
            // This iPhone already holds the key of that person for this hub.
            await model.env.presenter.alert(title: String(localized: L.samePerson(person ?? "")), message: nil,
                                            button: nil)
            return .dropped
        } catch let error as HubError {
            return error.code == .notFound ? .problem(.startAgain) : .problem(LinkProblem(error: error))
        } catch {
            return .problem(.startAgain)
        }
    }
}
