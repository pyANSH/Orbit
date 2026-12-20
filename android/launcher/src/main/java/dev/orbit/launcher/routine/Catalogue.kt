// SPDX-License-Identifier: GPL-3.0-or-later
package dev.orbit.launcher.routine

/**
 * Orbit's own recommendation: well-known apps per kind, by package name, and what Android's app category
 * ([android.content.pm.ApplicationInfo.category], passed in as a plain number) says when an app isn't listed. It only
 * gives a head start: what the person actually opens soon counts for more ([Routine]). An app not installed is never
 * shown, so the list says nothing about the phone.
 */
object Catalogue {
    // ApplicationInfo.CATEGORY_* (fixed numbers of Android's API)
    const val CATEGORY_GAME = 0
    const val CATEGORY_AUDIO = 1
    const val CATEGORY_VIDEO = 2
    const val CATEGORY_SOCIAL = 4
    const val CATEGORY_MAPS = 6
    const val CATEGORY_PRODUCTIVITY = 7

    val STUDY = setOf(
        "com.google.android.apps.classroom", "com.duolingo", "org.khanacademy.android", "com.quizlet.quizletandroid", "com.ichi2.anki",
        "com.microblink.photomath", "org.coursera.android", "com.udemy.android", "org.wikipedia", "com.google.android.apps.docs.editors.docs",
    )
    val WORK = setOf(
        "com.microsoft.teams", "com.microsoft.office.outlook", "com.Slack", "us.zoom.videomeetings", "com.google.android.apps.meetings", "com.google.android.apps.tachyon",
        "com.google.android.apps.dynamite", "com.cisco.webex.meetings", "com.google.android.gm", "com.google.android.calendar",
        "com.microsoft.office.word", "com.microsoft.office.excel", "com.microsoft.office.powerpoint", "com.microsoft.office.officehubrow",
        "com.microsoft.skydrive", "com.google.android.apps.docs", "com.google.android.apps.docs.editors.docs", "com.google.android.apps.docs.editors.sheets",
        "com.google.android.apps.docs.editors.slides", "com.atlassian.android.jira.core", "com.trello", "com.asana.app", "notion.id", "com.azure.authenticator",
    )
    val FREELANCE = setOf(
        "com.upwork.android.apps.main", "com.fiverr.fiverr", "com.paypal.android.p2pmobile", "com.transferwise.android", "com.canva.editor",
        "com.figma.mirror", "com.github.android", "com.Slack", "us.zoom.videomeetings", "com.google.android.gm", "com.google.android.calendar",
        "com.google.android.apps.docs", "com.google.android.apps.docs.editors.docs", "notion.id", "com.trello", "com.adobe.reader", "com.dropbox.android",
    )
    val READING = setOf(
        "com.amazon.kindle", "com.google.android.apps.books", "com.ideashower.readitlater.pro", "com.overdrive.mobile.android.libby", "com.audible.application",
        "com.flyersoft.moonreader", "wp.wattpad",
    )
    val MUSIC = setOf(
        "com.spotify.music", "com.google.android.apps.youtube.music", "com.apple.android.music", "com.amazon.mp3", "deezer.android.app",
        "com.soundcloud.android", "com.aspiro.tidal", "com.jio.media.jiobeats", "com.pandora.android",
    )
    val PODCASTS = setOf("au.com.shiftyjelly.pocketcasts", "de.danoeh.antennapod", "fm.castbox.audiobook.radio.podcast", "com.bambuna.podcastaddict")
    val NOTES = setOf("com.google.android.keep", "com.microsoft.office.onenote", "notion.id", "md.obsidian", "com.evernote", "com.samsung.android.app.notes")
    val MAPS = setOf("com.google.android.apps.maps", "com.waze", "com.citymapper.app.release", "net.osmand", "app.organicmaps")
    val FITNESS = setOf(
        "com.strava", "com.google.android.apps.fitness", "com.sec.android.app.shealth", "com.fitbit.FitbitMobile", "com.nike.plusgps", "com.runtastic.android",
    )

    /** Paying at a shop, a stall or a friend: UPI, wallets, tap to pay. */
    val PAYMENTS = setOf(
        "com.google.android.apps.nbu.paisa.user", "com.phonepe.app", "net.one97.paytm", "in.org.npci.upiapp", "com.dreamplug.androidapp",
        "com.mobikwik_new", "com.google.android.apps.walletnfcrel", "com.samsung.android.spay",
        "com.samsung.android.samsungpay.gear", "com.paypal.android.p2pmobile", "com.venmo", "com.squareup.cash", "com.revolut.revolut",
        "com.zellepay.zelle", "com.bharatpe.app", "com.freecharge.android",
    )
    /** Calling and texting: the phone's own apps on common makers, and the big messengers. */
    val CALLS = setOf(
        "com.google.android.dialer", "com.samsung.android.dialer", "com.android.dialer", "com.android.contacts", "com.oneplus.dialer",
        "com.asus.contacts", "com.android.incallui", "com.truecaller",
        "com.google.android.apps.messaging", "com.samsung.android.messaging", "com.android.mms",
        "com.whatsapp", "org.telegram.messenger", "org.thoughtcrime.securesms",
    )
    /** Getting somewhere: rides, transit, tickets. */
    val RIDES = setOf(
        "com.ubercab", "com.olacabs.customer", "com.rapido.passenger", "com.lyft.android", "ee.mtakso.client", "com.grabtaxi.passenger",
        "in.redbus.android", "com.irctc.railconnect", "cris.org.in.prs.ima", "com.namma.yatri", "in.juspay.nammayatri", "com.citymapper.app.release",
        "com.moovit.android",
    )

    /** Never in Study, Work or Freelance unless the person picks them there. */
    val DISTRACTIONS = setOf(
        "com.instagram.android", "com.facebook.katana", "com.zhiliaoapp.musically", "com.ss.android.ugc.trill", "com.snapchat.android",
        "com.twitter.android", "com.reddit.frontpage", "com.google.android.youtube", "com.netflix.mediaclient", "com.amazon.avod.thirdpartyclient",
        "com.disney.disneyplus", "tv.twitch.android.app", "com.pinterest",
    )

    /** How strongly Orbit recommends an app for [moment], 0 (not at all) to 1 (a well-known app for it). */
    fun prior(moment: Moment, pkg: String, category: Int): Double = when (moment) {
        Moment.Study -> when {
            pkg in STUDY -> 1.0
            pkg in NOTES -> 0.8
            pkg in READING -> 0.5
            category == CATEGORY_PRODUCTIVITY -> 0.25
            else -> 0.0
        }
        Moment.Work -> when {
            pkg in WORK -> 1.0
            category == CATEGORY_PRODUCTIVITY -> 0.25
            else -> 0.0
        }
        Moment.Freelance -> when {
            pkg in FREELANCE -> 1.0
            pkg in NOTES -> 0.4
            category == CATEGORY_PRODUCTIVITY -> 0.25
            else -> 0.0
        }
        Moment.Out -> when {
            pkg in PAYMENTS -> 1.0
            pkg in CALLS -> 0.95
            pkg in MAPS || pkg in RIDES -> 0.85
            pkg in MUSIC || pkg in PODCASTS -> 0.4
            category == CATEGORY_MAPS -> 0.6
            else -> 0.0
        }
        Moment.Move -> when {
            pkg in MUSIC || pkg in PODCASTS -> 1.0
            pkg in FITNESS || pkg in MAPS -> 0.8
            pkg in NOTES -> 0.5
            pkg in READING -> 0.4
            category == CATEGORY_AUDIO -> 0.6
            category == CATEGORY_MAPS -> 0.5
            else -> 0.0
        }
        Moment.Listen -> when {
            pkg in MUSIC || pkg in PODCASTS -> 1.0
            pkg == "com.audible.application" || pkg == "com.overdrive.mobile.android.libby" -> 0.9
            pkg in READING -> 0.3
            category == CATEGORY_AUDIO -> 0.7
            else -> 0.0
        }
    }

    /** In the catalogue's own list for [moment] (not only by category): see [telling] for what learned hours and "Keep work out of free time" go by. */
    fun listed(moment: Moment, pkg: String): Boolean = when (moment) {
        Moment.Study -> pkg in STUDY || pkg in NOTES
        Moment.Work -> pkg in WORK
        Moment.Freelance -> pkg in FREELANCE
        Moment.Out -> pkg in PAYMENTS || pkg in CALLS || pkg in MAPS || pkg in RIDES
        Moment.Move -> pkg in MUSIC || pkg in PODCASTS || pkg in FITNESS || pkg in MAPS
        Moment.Listen -> pkg in MUSIC || pkg in PODCASTS
    }

    /**
     * Work apps that most people also use outside work. They are recommended like the others, but opening them says
     * nothing about which moment it is: they make no learned hours and aren't damped outside Work.
     */
    val EVERYDAY = setOf(
        "com.google.android.gm", "com.google.android.calendar", "com.google.android.apps.docs", "com.google.android.apps.docs.editors.docs",
        "com.google.android.apps.docs.editors.sheets", "com.google.android.apps.docs.editors.slides", "com.google.android.apps.tachyon",
        "com.microsoft.skydrive", "com.azure.authenticator", "com.paypal.android.p2pmobile", "com.transferwise.android", "com.adobe.reader", "com.dropbox.android",
    )

    /** Listed for [moment] and telling of it: not an [EVERYDAY] app, nor a notes app. */
    fun telling(moment: Moment, pkg: String): Boolean = listed(moment, pkg) && pkg !in EVERYDAY && pkg !in NOTES

    /** Games, social apps and video: kept out of Study, Work and Freelance unless picked. */
    fun distraction(pkg: String, category: Int): Boolean =
        pkg in DISTRACTIONS || category == CATEGORY_GAME || category == CATEGORY_SOCIAL || category == CATEGORY_VIDEO
}
