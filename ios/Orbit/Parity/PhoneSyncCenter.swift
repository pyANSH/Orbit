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
        didSet { UserDefaults.standard.set(screenshotPC, forKey: "screenshotPC") }
    }

    weak var store: Store?
    private let events = EKEventStore()
    private var lastEvents: [CalEvent]?
    private var lastSent: Date?
    private var calendarWasOn = false
    private var shots = ScreenshotWatch(since: UserDefaults.standard.object(forKey: "screenshotsSince") as? Date)
    private var watchingPhotos = false
    private var sendingShots = false
    private var battery = BatteryWatch()
    private var observers: [NSObjectProtocol] = []

    private override init() {
        screenshotPC = UserDefaults.standard.string(forKey: "screenshotPC")
        super.init()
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

    private func recentScreenshots() -> [PHAsset] {
        let o = PHFetchOptions()
        o.predicate = NSPredicate(format: "(mediaSubtypes & %d) != 0", PHAssetMediaSubtype.photoScreenshot.rawValue)
        o.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: false)]
        o.fetchLimit = 10
        let r = PHAsset.fetchAssets(with: .image, options: o)
        return (0..<r.count).map { r.object(at: $0) }
    }

    private func sendNewScreenshots() async {
        guard Features.isOn("screenshots"), !OrbitOff.isOff, !sendingShots, let store, let pc = screenshotPC, let a = store.agent(pc) else { return }
        sendingShots = true
        defer { sendingShots = false }
        let assets = recentScreenshots()
        let ids = shots.pick(assets.map { (id: $0.localIdentifier, created: $0.creationDate) }, now: Date())
        UserDefaults.standard.set(shots.since, forKey: "screenshotsSince")
        for asset in assets where ids.contains(asset.localIdentifier) {
            guard let data = await Self.imageData(asset), data.count <= ScreenshotWatch.maxBytes else { continue }
            let name = ScreenshotWatch.name(asset.creationDate ?? Date(), ext: "png")
            do {
                _ = try await store.client(a).phoneScreenshot(data, name: name)
                store.toast = "Screenshot sent to \(a.name)"
            } catch let e as APIError where e.status == 409 {
                store.toast = "Turn on Screenshots from phones on \(a.name)"
            } catch {
                store.toast = error.localizedDescription
            }
        }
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
