# Recover PC sound without interrupting the microphone

Playback returned after a reconnect. Both ends restarted, so the original cause remains unknown.

Orbit keeps a healthy [listen request](../../agent/internal/server/pcsound.go) open during local repairs. This preserves [microphone forwarding](../../agent/internal/server/pcmic.go) and the virtual cable. Ordinary silence never triggers a restart.

## Mac listener

Orbit checks for an output before connecting. After a valid response, [`macPCOutput`](../../agent/internal/server/pcsound_mac.go) retries even if the player fails to open the first time. The reader waits up to 100 ms for startup, then discards audio until the player is ready. Five seconds without network data still ends the request.

* Orbit reports `playing` after a fresh [output callback](https://developer.apple.com/documentation/audiotoolbox/audioqueueoutputcallback) successfully [requeues a buffer](https://developer.apple.com/documentation/audiotoolbox/audioqueueenqueuebuffer%28_%3A_%3A_%3A_%3A%29). Silent buffers count. Callback progress alone cannot prove audibility.
* Orbit replaces a stopped player, a player that fails to enqueue a buffer, or one that stops returning buffers for two seconds while data arrives. A read gap over 500 ms resets the grace period. [Route checks](../../agent/internal/audio/macaudio.go) require three consecutive observations of the same mismatch between the [queue device](https://developer.apple.com/documentation/audiotoolbox/kaudioqueueproperty_currentdevice) and the [default output](https://developer.apple.com/documentation/coreaudio/kaudiohardwarepropertydefaultoutputdevice).
* A worker [retires the old queue](../../agent/internal/audio/queue_darwin.go) before opening another. A blocked native stop delays replacement while network reads continue. Retries wait 1, 2 and 4 seconds, then 20 seconds between attempts. Five seconds of sustained progress resets the delay.

## Windows sender

[`listenServe`](../../agent/internal/server/phonelink.go) returns HTTP 409 if the first capture fails to open. Only a successful, still-current request can replace the listener. Orbit checks for microphone demand only after registration. [`startPCCapture`](../../agent/internal/server/pccapture.go) rejects canceled or superseded requests and closes late results. Orbit allows two initial opens and one replacement at a time across the process. A blocked native open holds its slot until cleanup finishes.

After a capture failure, Orbit discards stale frames and sends silence during recovery. Retries wait 1, 2, 4, 8 and 16 seconds, then 20 seconds between attempts. A new default output can trigger an immediate retry.

* [WASAPI loopback](https://learn.microsoft.com/en-us/windows/win32/coreaudio/loopback-recording) follows the [default playback endpoint](https://learn.microsoft.com/en-us/windows/win32/api/mmdeviceapi/nf-mmdeviceapi-immdeviceenumerator-getdefaultaudioendpoint). Teams can use another one.
* On a route change, Orbit [rechecks the listener and capture](../../agent/internal/server/listenmute.go) before moving the mute to the new output. If the transfer fails, Orbit keeps the old mute and [retries after 1, 2 and 4 seconds](../../agent/internal/server/pccapture.go). A persistent Windows failure can leave the new output audible. Retries stop on success so a later manual unmute sticks.
* The last listener releases only a mute Orbit applied. Crash recovery matches hashes of endpoint IDs and defers disconnected outputs.
* [Capture checks](../../agent/internal/audio/pcprogress.go) require pending data with no frame delivery for three consecutive one-second checks to declare a stall. [Empty reads](https://learn.microsoft.com/en-us/windows/win32/api/audioclient/nf-audioclient-iaudiocaptureclient-getbuffer) and [silent packets](https://learn.microsoft.com/en-us/windows/win32/api/audioclient/ne-audioclient-_audclnt_bufferflags) alone are normal. [Capture counters](../../agent/internal/audio/loopback_windows.go) separate silent frames from padding added by the sender. [Endpoint peaks](https://learn.microsoft.com/en-us/windows/win32/api/endpointvolume/nf-endpointvolume-iaudiometerinformation-getpeakvalue) are diagnostic only. Another app can supply a peak.

## Verification

Focused Mac recovery tests and synthetic Windows checks passed. The audio and server packages cross-compiled offline for Windows amd64. Full recovery requires updated builds on both computers. Neither change has been installed or tested on a live audio route.

Reserve these checks for a separately authorized window outside live calls.

1. Pause and resume a Windows test clip. Confirm sound returns on the Mac without a restart.
2. Switch each computer's output in turn. Verify the Mac follows the selected route, Windows restores the previous mute state and the listen request stays open.
3. Check both directions after a quiet interval in a test call. End sharing and verify the previous microphone and speaker settings return.
