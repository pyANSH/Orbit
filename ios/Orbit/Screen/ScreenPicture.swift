// SPDX-License-Identifier: GPL-3.0-or-later
import AVKit

/// The screen stays mounted under the floating window. Restore returns to the same session and layer.
@MainActor
final class ScreenPicture: NSObject, @preconcurrency AVPictureInPictureControllerDelegate, AVPictureInPictureSampleBufferPlaybackDelegate {
    private var controller: AVPictureInPictureController?
    private var finished: ((String?) -> Void)?
    private var observation: NSKeyValueObservation?
    private var timeout: Task<Void, Never>?
    private var requested = false

    static var supported: Bool { AVPictureInPictureController.isPictureInPictureSupported() }

    func prepare(_ layer: AVSampleBufferDisplayLayer) {
        guard Self.supported else { return }
        let source = AVPictureInPictureController.ContentSource(sampleBufferDisplayLayer: layer, playbackDelegate: self)
        let controller = AVPictureInPictureController(contentSource: source)
        controller.delegate = self
        controller.requiresLinearPlayback = true
        controller.canStartPictureInPictureAutomaticallyFromInline = false
        self.controller = controller
    }

    func start(finished: @escaping (String?) -> Void) {
        guard let controller else { finished("Picture in Picture isn't available."); return }
        do { try PhoneAudio.shared.begin(.picture) { [weak self] in self?.stop() } }
        catch { finished(error.localizedDescription); return }
        self.finished = finished
        requested = false
        observation = controller.observe(\.isPictureInPicturePossible, options: [.initial, .new]) { [weak self] controller, _ in
            Task { @MainActor in
                guard let self, self.finished != nil, !self.requested, self.controller === controller,
                      controller.isPictureInPicturePossible else { return }
                self.requested = true
                controller.startPictureInPicture()
            }
        }
        timeout = Task { [weak self] in
            try? await Task.sleep(for: .seconds(5))
            if !Task.isCancelled { self?.stop("Couldn't start Picture in Picture.") }
        }
    }

    /// A tap on Return keeps input blocked through the system's transition.
    func requestStop() {
        if controller?.isPictureInPictureActive == true { controller?.stopPictureInPicture() }
        else { stop() }
    }

    func stop(_ error: String? = nil) {
        guard let finished else { return }
        self.finished = nil
        timeout?.cancel()
        observation = nil
        if requested { controller?.stopPictureInPicture() }
        PhoneAudio.shared.end(.picture)
        finished(error)
    }

    func pictureInPictureControllerDidStartPictureInPicture(_ controller: AVPictureInPictureController) {
        guard self.controller === controller, finished != nil else { controller.stopPictureInPicture(); return }
        timeout?.cancel()
        observation = nil
    }

    func pictureInPictureController(_ controller: AVPictureInPictureController, failedToStartPictureInPictureWithError error: Error) {
        if self.controller === controller { stop(error.localizedDescription) }
    }

    func pictureInPictureControllerDidStopPictureInPicture(_ controller: AVPictureInPictureController) {
        if self.controller === controller { requested = false; stop() }
    }

    func pictureInPictureController(_ controller: AVPictureInPictureController,
                                    restoreUserInterfaceForPictureInPictureStopWithCompletionHandler completionHandler: @escaping (Bool) -> Void) {
        completionHandler(self.controller === controller && finished != nil)
    }

    nonisolated func pictureInPictureControllerTimeRangeForPlayback(_ controller: AVPictureInPictureController) -> CMTimeRange {
        CMTimeRange(start: .zero, duration: .positiveInfinity)
    }

    nonisolated func pictureInPictureControllerIsPlaybackPaused(_ controller: AVPictureInPictureController) -> Bool { false }
    nonisolated func pictureInPictureController(_ controller: AVPictureInPictureController, setPlaying playing: Bool) {
        if !playing {
            Task { @MainActor [weak self] in
                if self?.controller === controller { self?.requestStop() }
            }
        }
    }
    nonisolated func pictureInPictureController(_ controller: AVPictureInPictureController, didTransitionToRenderSize newRenderSize: CMVideoDimensions) {}
    nonisolated func pictureInPictureController(_ controller: AVPictureInPictureController, skipByInterval skipInterval: CMTime,
                                    completion completionHandler: @escaping () -> Void) { completionHandler() }
}
