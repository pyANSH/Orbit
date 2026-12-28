// SPDX-License-Identifier: GPL-3.0-or-later
import EventKit
import Foundation
import Photos
import SwiftUI
import UIKit
import UserNotifications

/// What this iPhone tells its PCs while Orbit is open, each behind its feature (Settings → Features): the calendar
/// (EventKit, PROTOCOL 25.1), new screenshots (Photos, PROTOCOL 29.2) and low battery alerts for your devices
/// (PROTOCOL 12). iOS runs none of this while Orbit is closed; the battery has a Shortcuts action for that
/// (Shared/ParityIntents.swift) and Focus a Focus filter.
@MainActor
final class PhoneSyncCenter: NSObject, ObservableObject, PHPhotoLibraryChangeObserver {
    static let shared = PhoneSyncCenter()

    @Published private(set) var calendarAccess = EKEventStore.authorizationStatus(for: .event)
    @Published private(set) var photosAccess = PHPhotoLibrary.authorizationStatus(for: .readWrite)
    /// The PC new screenshots go to (its id); nil: none chosen yet.
    @Published var screenshotPC: String? {
        didSet {
            guard screenshotPC != oldValue else { return }
            UserDefaults.standard.set(screenshotPC, forKey: "screenshotPC")
            skipShots() // what was taken before this PC was chosen isn't for it
        }
    }

    weak var store: Store?
    private let events = EKEventStore()
    private var lastEvents: [CalEvent]?
    private var lastSent: Date?
    /// The PCs have events of this iPhone. Kept between starts: access taken away in iOS Settings ends Orbit.
    private var calendarWasOn = UserDefaults.standard.bool(forKey: "calendarShared") {
        didSet { UserDefaults.standard.set(calendarWasOn, forKey: "calendarShared") }
    }
    private var shots = PhoneSyncCenter.savedShots()
    /// Why the last screenshot didn't get there, so it is said once and not at every try.
    private var shotError: String?
    private var watchingPhotos = false
    private var sendingShots = false
    var incomingClip: Task<Void, Never>?
    var outgoingClip: Task<Void, Never>?
    var savingShots = false
    @Published var shotFailure: String?

    func imported(_ id: String) {
        shots.done(id)
        saveShots()
    }
    private var battery = BatteryWatch()
    private var observers: [NSObjectProtocol] = []

    private override init() {
        screenshotPC = UserDefaults.standard.string(forKey: "screenshotPC")
        super.init()
        Features.changed.append { [weak self] id in
            if (id == "clipboard" || id == "files") && !Features.isOn(id) {
                Task { @MainActor in
                    self?.store?.clearPendingShots()
                    self?.shotFailure = nil
                }
            }
            if id == "clipboard" {
                Task { @MainActor in
                    self?.incomingClip?.cancel()
                    self?.outgoingClip?.cancel()
                    if let store = self?.store {
                        _ = store.clip.changed(UIPasteboard.general.changeCount)
                        UserDefaults.standard.set(store.clip.lastChange, forKey: "clipChange")
                    }
                }
            }
            guard id == "screenshots" else { return }
            Task { @MainActor in self?.skipShots() }
        }
        let nc = NotificationCenter.default
        observers.append(nc.addObserver(forName: .EKEventStoreChanged, object: events, queue: .main) { [weak self] _ in
            Task { @MainActor in await self?.syncCalendar(force: false) }
        })
        observers.append(nc.addObserver(forName: UIPasteboard.changedNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.store?.checkClipboard() }
        })
    }

    /// Called by the app's foreground loop (every 10 s) and when Orbit comes to the front.
    func tick(_ store: Store) async {
        self.store = store
        store.checkClipboard()
        if store.inbox.history.pendingShots.isEmpty { shotFailure = nil }
        if shotFailure == nil { resumeShots(store) }
        await syncCalendar(force: false)
        startPhotos()
        alertLowBatteries(store)
    }

    // MARK: calendar (PROTOCOL 25.1)

    func askCalendar() async {
        _ = try? await events.requestFullAccessToEvents()
        calendarAccess = EKEventStore.authorizationStatus(for: .event)
        await syncCalendar(force: true)
    }

    var calendarAllowed: Bool { calendarAccess == .fullAccess }

    /// Sends the next 24 h when they changed (10 s apart at most) or every 15 min; turning the feature off sends one
    /// empty list, so the PCs forget this iPhone's events.
    func syncCalendar(force: Bool) async {
        calendarAccess = EKEventStore.authorizationStatus(for: .event)
        guard let store, !OrbitOff.isOff else { return }
        let on = Features.isOn("calendar") && calendarAllowed
        let now = Date()
        if !on {
            if calendarWasOn, await store.postToPCs(CalendarSync.message([], from: store.phoneId, now: now)) {
                calendarWasOn = false
                lastEvents = nil
            }
            return
        }
        let list = CalendarSync.build(readCalendar(now), now: now)
        guard force || CalendarSync.due(list, last: lastEvents, lastAt: lastSent, now: now) else { return }
        if await store.postToPCs(CalendarSync.message(list, from: store.phoneId, now: now)) {
            lastEvents = list
            lastSent = now
            calendarWasOn = true
        }
    }

    private func readCalendar(_ now: Date) -> [CalendarSync.Row] {
        let pred = events.predicateForEvents(withStart: now.addingTimeInterval(-3600), end: now.addingTimeInterval(CalendarSync.window),
                                             calendars: nil)
        return events.events(matching: pred).map { e in
            let me = e.attendees?.first { $0.isCurrentUser }
            return CalendarSync.Row(eventId: e.calendarItemIdentifier, begin: e.startDate, end: e.endDate, title: e.title,
                                    location: e.location, notes: e.notes, url: e.url?.absoluteString, allDay: e.isAllDay,
                                    busy: e.availability != .free, cancelled: e.status == .canceled,
                                    declined: me?.participantStatus == .declined)
        }
    }

    // MARK: screenshots (PROTOCOL 29.2)

    var photosAllowed: Bool { photosAccess == .authorized }

    func askPhotos() async {
        photosAccess = await PHPhotoLibrary.requestAuthorization(for: .readWrite)
        startPhotos()
    }

    private func startPhotos() {
        photosAccess = PHPhotoLibrary.authorizationStatus(for: .readWrite)
        guard photosAllowed, Features.isOn("screenshots") else { return }
        if !watchingPhotos {
            watchingPhotos = true
            PHPhotoLibrary.shared().register(self)
        }
        Task { await sendNewScreenshots() } // also those taken while Orbit was in the background
    }

    nonisolated func photoLibraryDidChange(_ changeInstance: PHChange) {
        Task { @MainActor in await self.sendNewScreenshots() }
    }

    /// What was taken until now is never sent: the feature was switched, or another PC was chosen.
    private func skipShots() {
        shots.skip(to: Date())
        saveShots()
    }

    private func saveShots() {
        UserDefaults.standard.set(try? JSONEncoder().encode(shots), forKey: "screenshotWatch")
    }

    private static func savedShots() -> ScreenshotWatch {
        let d = UserDefaults.standard
        if let s = d.data(forKey: "screenshotWatch"), let w = try? JSONDecoder().decode(ScreenshotWatch.self, from: s) { return w }
        return ScreenshotWatch(since: d.object(forKey: "screenshotsSince") as? Date) // up to 5.1.7
    }

    private func screenshots(from: Date) -> [PHAsset] {
        let o = PHFetchOptions()
        o.predicate = NSPredicate(format: "(mediaSubtypes & %d) != 0 AND creationDate >= %@", PHAssetMediaSubtype.photoScreenshot.rawValue,
                                  from as NSDate)
        o.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: true)]
        let r = PHAsset.fetchAssets(with: .image, options: o)
        return (0..<r.count).map { r.object(at: $0) }
    }

    /// Sends what is new, oldest first. One that doesn't get there stays for the next look; why is said once.
    private func sendNewScreenshots() async {
        guard sendsShots(to: screenshotPC), !sendingShots, let store, let pc = screenshotPC, let a = store.agent(pc) else { return }
        sendingShots = true
        defer { sendingShots = false }
        let now = Date()
        let assets = screenshots(from: shots.from(now))
        let ids = shots.pick(assets.map { (id: $0.localIdentifier, created: $0.creationDate) }, now: now)
        var all = true
        for id in ids {
            guard let asset = assets.first(where: { $0.localIdentifier == id }) else { continue }
            guard let data = await Self.imageData(asset) else { all = false; continue } // not on this iPhone yet
            // The switch or the PC may have changed while the last one was on its way.
            guard sendsShots(to: pc) else { return }
            guard data.count <= ScreenshotWatch.maxBytes else {
                store.toast = "A screenshot is over 25 MB, so it wasn't sent"
                shots.done(id)
                continue
            }
            let name = ScreenshotWatch.name(asset.creationDate ?? now, ext: "png")
            do {
                _ = try await store.client(a).phoneScreenshot(data, name: name)
                shots.done(id)
                shotError = nil
                store.toast = "Screenshot sent to \(a.name)"
            } catch {
                let status = (error as? APIError)?.status
                let why = status == 409 ? "Turn on Screenshots from phones on \(a.name)" : error.localizedDescription
                if why != shotError { store.toast = why }
                shotError = why
                if ScreenshotWatch.final(status) { shots.done(id); continue }
                all = false
                break // the others would fail the same way
            }
        }
        guard screenshotPC == pc else { return }
        if all { shots.finished(now) }
        saveShots()
    }

    private func sendsShots(to pc: String?) -> Bool {
        pc != nil && pc == screenshotPC && Features.isOn("screenshots") && !OrbitOff.isOff && photosAllowed
    }

    private static func imageData(_ asset: PHAsset) async -> Data? {
        await withCheckedContinuation { c in
            let o = PHImageRequestOptions()
            o.isNetworkAccessAllowed = false
            o.deliveryMode = .highQualityFormat
            o.version = .current
            PHImageManager.default().requestImageDataAndOrientation(for: asset, options: o) { data, _, _, _ in
                c.resume(returning: data)
            }
        }
    }

    // MARK: low battery alerts (PROTOCOL 12)

    private func alertLowBatteries(_ store: Store) {
        guard Features.isOn("alerts") else { return }
        for d in battery.check(store.devices, phoneId: store.phoneId) {
            let c = UNMutableNotificationContent()
            c.title = "Low battery"
            c.body = BatteryWatch.text(d)
            c.sound = .default
            UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "battery-\(d.id)", content: c, trigger: nil))
            store.toast = c.body
        }
    }
}
