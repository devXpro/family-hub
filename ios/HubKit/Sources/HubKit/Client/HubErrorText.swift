import Foundation

/// The words for an error, as the web words it: the string key (the web's i18n key, which the app's string catalogue
/// reuses) and the web's English and Russian texts. Unknown codes use `error.generic`, as the web's `errorText` does.
///
/// HubKit has no string catalogue of its own: the app looks the key up in its `Localizable.xcstrings` and may fall
/// back to `english`. Sources: the gatekeeper UI's `ui/src/i18n/{en,ru}.json` (`error.*`), the hub web's
/// `web/src/i18n/{en,ru}.json` (`error.module_off`) and `ios/design/IA.md` (`ios.offline.device.*`).
public struct HubErrorText: Sendable, Hashable {
    /// The string key, e.g. `error.no_session`.
    public let key: String
    /// The web's English text.
    public let english: String
    /// The web's Russian text.
    public let russian: String

    /// The title of an error alert: "That didn't work".
    public static let title = HubErrorText(key: "error.title", english: "That didn't work", russian: "Не получилось")

    /// The fallback for any code without words of its own.
    public static let generic = HubErrorText(key: "error.generic", english: "Something went wrong. Try again.",
                                             russian: "Что-то пошло не так. Попробуйте ещё раз.")

    /// The table, by the hub's code (`HubErrorCode.wire`). `unreachable` uses the web's "offline" words (the web has
    /// one state for both); `offline` is the app's own device-offline text.
    public static let table: [String: HubErrorText] = [
        "access_ended": .init(key: "error.access_ended", english: "Your access has ended. Ask the owner to extend it.",
                              russian: "Ваш доступ закончился. Попросите владельца продлить его."),
        "attestation_invalid": .init(key: "ios.attest.unsupported.text",
                                     english: "This iPhone can't prove the app is genuine.",
                                     russian: "Этот iPhone не может подтвердить подлинность приложения."),
        "conflict": .init(key: "error.conflict", english: "That already exists.", russian: "Такое уже есть."),
        "forbidden": .init(key: "error.forbidden", english: "You don't have permission to do this.",
                           russian: "На это у вас нет прав."),
        "internal": .init(key: "error.internal", english: "Something broke on the hub. Try later.",
                          russian: "Ошибка на сервере хаба. Попробуйте позже."),
        "invalid": .init(key: "error.invalid", english: "Check what you entered.",
                         russian: "Проверьте введённые данные."),
        "invalid_permission": .init(key: "error.invalid_permission",
                                    english: "That is no longer offered — reload the page.",
                                    russian: "Этого больше нет — обновите страницу."),
        "last_owner": .init(key: "error.last_owner",
                            english: "You're the family's last owner. Delete the family instead.",
                            russian: "Вы последний владелец семьи. Вместо этого удалите семью."),
        "module_off": .init(key: "error.module_off",
                            english: "This service is switched off: you can't sign in to it now.",
                            russian: "Сервис выключен: войти в него сейчас нельзя."),
        "no_session": .init(key: "error.no_session", english: "Session expired — please sign in again",
                            russian: "Сеанс истёк — войдите снова"),
        "not_found": .init(key: "error.not_found", english: "This no longer exists.", russian: "Этого уже нет."),
        "rate_limited": .init(key: "error.rate_limited", english: "Too many tries. Wait a minute.",
                              russian: "Слишком много попыток. Подождите минуту."),
        "step_up_required": .init(key: "error.step_up_required", english: "Please confirm it's you.",
                                  russian: "Нужно подтвердить, что это вы."),
        "upstream": .init(key: "error.upstream", english: "The service didn't answer. Try later.",
                          russian: "Сервис не ответил. Попробуйте позже."),
        "superadmin": .init(key: "error.superadmin", english: "The hub administrator's account can't be deleted here.",
                            russian: "Аккаунт администратора хаба отсюда не удалить."),
        "unreachable": .init(key: "error.offline", english: "The hub can't be reached right now. Check your internet.",
                             russian: "Хаб сейчас недоступен. Проверьте интернет."),
        "offline": .init(key: "ios.offline.device.text",
                         english: "Connect to Wi-Fi or mobile data. The app reconnects by itself.",
                         russian: "Подключитесь к Wi-Fi или мобильной сети. Приложение переподключится само."),
    ]

    /// The words for `code`: its own, else the generic ones.
    public static func of(_ code: HubErrorCode) -> HubErrorText { table[code.wire] ?? generic }
}

extension HubError {
    /// The words for this error (`HubErrorText.of(code)`).
    public var text: HubErrorText { HubErrorText.of(code) }
}
