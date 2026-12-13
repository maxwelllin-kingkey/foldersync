import Foundation

/// The app's text in the phone's language (the .lproj string tables, made
/// from ../../strings/*.json by strings/generate.py), its places ("{0}",
/// "{1}" there) filled with the values given, in order.
func L(_ key: String, _ values: Any...) -> String {
    let format = Bundle.main.localizedString(forKey: key, value: nil, table: nil)
    if values.isEmpty { return format }
    return String(format: format, arguments: values.map { "\($0)" as NSString })
}
