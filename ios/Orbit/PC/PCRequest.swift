// SPDX-License-Identifier: GPL-3.0-or-later
import SwiftUI

extension Store {
    func pcError(_ error: Error, from agent: PairedAgent) -> String {
        if (error as? APIError)?.status == 404 {
            return "Update Orbithread on \(agent.name) to use this."
        }
        if (error as? APIError)?.status == 403 {
            return "\(agent.name) refused this request. Check this iPhone's permissions in Orbithread on that PC."
        }
        if (error as? APIError)?.status == 401 { show(error, from: agent) }
        return error.localizedDescription
    }
}
