// SPDX-License-Identifier: GPL-3.0-or-later
@file:OptIn(ExperimentalMaterial3Api::class, androidx.compose.foundation.ExperimentalFoundationApi::class)

package dev.orbit.app.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import dev.orbit.app.R
import dev.orbit.app.notes.NotesVault
import dev.orbit.shared.Format
import dev.orbit.shared.Markdown
import dev.orbit.shared.MdBlock
import dev.orbit.shared.MdSpan
import dev.orbit.shared.MdTarget
import dev.orbit.shared.VaultSearch
import dev.orbit.shared.VaultStatus

// Orbit Notes: the pieces the Notes screen is built from (rows, the Markdown reader, states, the import card).

/** Reading text: a little larger and airier than the app's body text, for long notes. */
@Composable
internal fun readingStyle(): TextStyle = MaterialTheme.typography.bodyLarge.copy(fontSize = 16.sp, lineHeight = 26.sp, color = Orbit.colors.text)

/** Search matches: a soft marker behind the text (readable in light and dark). */
@Composable
internal fun markColor(): Color = Orbit.colors.warn.copy(alpha = if (Orbit.colors.isDark) 0.34f else 0.28f)

/** [text] with [ranges] marked. */
internal fun marked(text: String, ranges: List<IntRange>, mark: Color): AnnotatedString = buildAnnotatedString {
    append(text)
    for (r in ranges) if (r.first >= 0 && r.last < text.length) addStyle(SpanStyle(background = mark, fontWeight = FontWeight.Medium), r.first, r.last + 1)
}

/** One row of a list: a note, file, folder, search hit or database. At least 56 dp tall, grows with large fonts. */
@Composable
internal fun NotesRow(
    icon: Int, title: AnnotatedString, subtitle: AnnotatedString? = null, meta: String? = null, waiting: Boolean = false,
    subtitleLines: Int = 1, onClickLabel: String? = null, onLongClick: (() -> Unit)? = null, onClick: () -> Unit,
) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 56.dp).clip(TileShape).background(c.surface)
            .combinedClickable(
                onClickLabel = onClickLabel, role = Role.Button, onLongClickLabel = if (onLongClick != null) "More" else null,
                onLongClick = onLongClick, onClick = onClick,
            ).padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(Modifier.size(36.dp).clip(ButtonShape).background(c.raised), contentAlignment = Alignment.Center) { Glyph(icon, c.text, 18.dp) }
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleSmall, color = c.text, maxLines = 2, overflow = TextOverflow.Ellipsis)
            if (subtitle != null && subtitle.isNotEmpty()) {
                Text(subtitle, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = subtitleLines, overflow = TextOverflow.Ellipsis)
            }
        }
        if (waiting) {
            Spacer(Modifier.width(8.dp))
            WaitingDot()
        }
        if (meta != null) {
            Spacer(Modifier.width(8.dp))
            Text(meta, style = MaterialTheme.typography.labelMedium.merge(Tabular), color = c.faint, maxLines = 1)
        }
    }
}

/** An edit of this note waits for a PC. */
@Composable
internal fun WaitingDot() = Box(Modifier.size(8.dp).clip(CircleShape).background(Orbit.colors.warn).semantics { contentDescription = "Not on your PCs yet" })

@Composable
internal fun NotesRow(
    icon: Int, title: String, subtitle: String? = null, meta: String? = null, waiting: Boolean = false, onClickLabel: String? = null,
    onLongClick: (() -> Unit)? = null, onClick: () -> Unit,
) = NotesRow(icon, AnnotatedString(title), subtitle?.let(::AnnotatedString), meta, waiting, 1, onClickLabel, onLongClick, onClick)

/** A centered message for an empty, loading or failed page, with one thing to do about it. */
@Composable
internal fun NotesEmpty(icon: Int, title: String, text: String? = null, action: String? = null, tint: Color = Orbit.colors.muted, progress: Float? = null, onAction: (() -> Unit)? = null) {
    val c = Orbit.colors
    Column(
        Modifier.fillMaxWidth().padding(horizontal = 32.dp, vertical = 40.dp).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite },
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Box(Modifier.size(56.dp).clip(CircleShape).background(c.surface), contentAlignment = Alignment.Center) { Glyph(icon, tint, 24.dp) }
        Spacer(Modifier.height(16.dp))
        Text(title, style = MaterialTheme.typography.titleMedium, color = c.text, textAlign = TextAlign.Center)
        if (text != null) {
            Spacer(Modifier.height(6.dp))
            Text(text, style = MaterialTheme.typography.bodyMedium, color = c.muted, textAlign = TextAlign.Center)
        }
        if (progress != null) {
            Spacer(Modifier.height(16.dp))
            LinearProgressIndicator({ progress }, Modifier.width(160.dp).height(4.dp), color = c.text, trackColor = c.line, strokeCap = StrokeCap.Round, gapSize = 0.dp, drawStopIndicator = {})
        }
        if (action != null && onAction != null) {
            Spacer(Modifier.height(16.dp))
            GhostButton(action, onAction)
        }
    }
}

/** A banner inside a list: a problem and what to do ("Desk doesn't share notes with this phone…" · Retry). */
@Composable
internal fun NotesBanner(text: String, icon: Int = R.drawable.ic_alert, tint: Color = Orbit.colors.warn, action: String? = null, onAction: (() -> Unit)? = null) {
    val c = Orbit.colors
    Row(
        Modifier.fillMaxWidth().clip(CardShape).background(c.surface).padding(start = 14.dp, end = 4.dp, top = 6.dp, bottom = 6.dp)
            .semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Glyph(icon, tint, 18.dp)
        Spacer(Modifier.width(12.dp))
        Text(text, style = MaterialTheme.typography.bodySmall, color = c.text, modifier = Modifier.weight(1f).padding(vertical = 8.dp))
        if (action != null && onAction != null) TextBtn(action, onAction) else Spacer(Modifier.width(10.dp))
    }
}

/** The dot + words of the header: where the copy stands. */
internal fun statusTint(s: VaultStatus, c: OrbitColors): Color = when {
    s.syncing -> c.muted
    s.error != null || s.failed > 0 -> c.bad
    s.online == false || s.pending > 0 -> c.warn
    s.syncedAt > 0 -> c.live
    else -> c.offline
}

/** A bulk import under way or just done: count, the file being sent, Stop; then the outcome and what was left out. */
@Composable
internal fun ImportCard(p: NotesVault.Import, onCancel: () -> Unit, onDismiss: () -> Unit) {
    val c = Orbit.colors
    Column(
        Modifier.fillMaxWidth().clip(CardShape).background(c.surface).padding(start = 16.dp, end = 6.dp, top = 8.dp, bottom = 12.dp)
            .semantics(mergeDescendants = false) { liveRegion = LiveRegionMode.Polite },
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            if (p.finished) {
                Glyph(if (p.ok) R.drawable.ic_check else R.drawable.ic_alert, if (p.ok) c.live else c.warn, 18.dp)
                Spacer(Modifier.width(10.dp))
            }
            Column(Modifier.weight(1f).padding(vertical = 8.dp)) {
                Text(if (p.finished) p.result else p.title, style = MaterialTheme.typography.titleSmall, color = c.text)
                if (!p.finished) {
                    val count = if (p.total > 1) "${(p.done + 1).coerceAtMost(p.total)} of ${p.total} · " else ""
                    val bytes = if (p.size > 0) " · ${Format.bytes(p.sent.coerceAtMost(p.size))} of ${Format.bytes(p.size)}" else if (p.sent > 0) " · ${Format.bytes(p.sent)}" else ""
                    Text(count + p.current.substringAfterLast('/') + bytes, style = MaterialTheme.typography.bodySmall.merge(Tabular), color = c.muted, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                }
            }
            if (p.finished) IconBtn(R.drawable.ic_close, "Dismiss", onDismiss) else TextBtn("Stop", onCancel)
        }
        if (!p.finished) {
            val one = if (p.size > 0) (p.sent.toFloat() / p.size).coerceIn(0f, 1f) else 0f
            val all = ((p.done + one) / p.total.coerceAtLeast(1)).coerceIn(0f, 1f)
            Spacer(Modifier.height(4.dp))
            if (p.total == 1 && p.size <= 0) LinearProgressIndicator(Modifier.fillMaxWidth().padding(end = 10.dp).height(4.dp), color = c.text, trackColor = c.line, strokeCap = StrokeCap.Round, gapSize = 0.dp)
            else LinearProgressIndicator({ all }, Modifier.fillMaxWidth().padding(end = 10.dp).height(4.dp), color = c.text, trackColor = c.line, strokeCap = StrokeCap.Round, gapSize = 0.dp, drawStopIndicator = {})
        }
        val left = p.failed.map { (path, why) -> "$path — $why" } + p.skipped.map { s -> "${s.path} — ${s.reason}" }
        if (left.isNotEmpty() && p.finished) {
            Spacer(Modifier.height(4.dp))
            left.take(5).forEach { Text(it, style = MaterialTheme.typography.bodySmall, color = c.muted, maxLines = 2, overflow = TextOverflow.Ellipsis, modifier = Modifier.padding(end = 10.dp, bottom = 2.dp)) }
            if (left.size > 5) Text("and ${left.size - 5} more", style = MaterialTheme.typography.bodySmall, color = c.faint)
        }
    }
}

/** The search / capture field of the Notes home: borderless on the surface layer, 52 dp, grows for several lines. */
@Composable
internal fun NotesInput(
    value: String, onChange: (String) -> Unit, placeholder: String, icon: Int, modifier: Modifier = Modifier, single: Boolean = true,
    action: ImeAction = ImeAction.Search, onAction: (() -> Unit)? = null, trailing: @Composable (() -> Unit)? = null,
) {
    val c = Orbit.colors
    val style = MaterialTheme.typography.bodyLarge.copy(color = c.text)
    BasicTextField(
        value, onChange, modifier.fillMaxWidth(), textStyle = style, singleLine = single, maxLines = if (single) 1 else 6,
        cursorBrush = SolidColor(c.text),
        keyboardOptions = KeyboardOptions(imeAction = action),
        keyboardActions = KeyboardActions(onSearch = { onAction?.invoke() }, onSend = { onAction?.invoke() }, onDone = { onAction?.invoke() }),
        decorationBox = { inner ->
            Row(
                Modifier.heightIn(min = 52.dp).clip(RoundedCornerShape(if (single) 26.dp else 20.dp)).background(c.surface).padding(start = 16.dp, end = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Glyph(icon, c.muted, 18.dp)
                Spacer(Modifier.width(12.dp))
                Box(Modifier.weight(1f).padding(vertical = 14.dp)) {
                    if (value.isEmpty()) Text(placeholder, style = style, color = c.faint, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    inner()
                }
                if (trailing != null) trailing() else Spacer(Modifier.width(12.dp))
            }
        },
    )
}

// ---- the Markdown reader -------------------------------------------------------------------------------------

/**
 * A note's blocks as list items (only what is on screen is laid out, so long notes scroll smoothly). Links call
 * [onLink]; [terms] of the search that led here are marked. Everything is plain styled text: no HTML is ever rendered.
 * [onTask]: a to-do's box was tapped — its number among the note's task items (Markdown.toggleTask); null = boxes
 * only show. [picture]: shows a picture of the vault in place (NotePicture); null = it stays a link. [key]: the items'
 * key prefix, unique per call when one list shows several runs of blocks (a checklist's text between its steps).
 */
internal fun LazyListScope.markdownItems(
    blocks: List<MdBlock>, terms: List<String>, onTask: ((Int) -> Unit)? = null,
    picture: (@Composable (MdTarget.Picture) -> Unit)? = null, key: String = "b", onLink: (MdTarget) -> Unit,
) {
    val tasks = IntArray(blocks.size)
    var n = 0
    blocks.forEachIndexed { i, b -> tasks[i] = if (b is MdBlock.Item && b.checked != null) n++ else -1 }
    itemsIndexed(blocks, key = { i, _ -> "$key$i" }, contentType = { _, b -> b::class }) { i, b ->
        val prev = blocks.getOrNull(i - 1)
        // Items of one list sit close together; everything else gets air.
        val gap = when {
            i == 0 -> 0.dp
            b is MdBlock.Heading -> if (b.level <= 2) 22.dp else 16.dp
            b is MdBlock.Item && prev is MdBlock.Item -> 4.dp
            else -> 12.dp
        }
        Box(Modifier.padding(top = gap)) {
            if (b is MdBlock.Image && picture != null) picture(b.picture)
            else MarkdownBlock(b, terms, onTask?.takeIf { tasks[i] >= 0 }?.let { toggle -> { toggle(tasks[i]) } }, onLink)
        }
    }
}

@Composable
private fun MarkdownBlock(b: MdBlock, terms: List<String>, onToggle: (() -> Unit)?, onLink: (MdTarget) -> Unit) {
    val c = Orbit.colors
    val body = readingStyle()
    val mark = markColor()
    @Composable fun text(spans: List<MdSpan>) = remember(spans, terms, c) { annotated(spans, c.live, c.raised, mark, terms, onLink) }
    when (b) {
        is MdBlock.Heading -> Text(
            text(b.spans),
            style = when (b.level) {
                1 -> MaterialTheme.typography.headlineSmall
                2 -> MaterialTheme.typography.titleLarge
                3 -> MaterialTheme.typography.titleMedium.copy(fontSize = 17.sp, lineHeight = 24.sp)
                else -> MaterialTheme.typography.titleMedium
            }.copy(color = c.text, fontWeight = FontWeight.SemiBold),
            modifier = Modifier.semantics { heading() },
        )
        is MdBlock.Paragraph -> Text(text(b.spans), style = body)
        is MdBlock.Item -> Row(Modifier.padding(start = (b.depth * 20).dp).semantics(mergeDescendants = true) {}) {
            when (b.checked) {
                null -> Text(b.marker, style = body.merge(Tabular).copy(color = c.muted), modifier = Modifier.widthIn(min = 24.dp).padding(end = 6.dp))
                // The box is 18 dp; what takes the tap is wider and as tall as the line, so it is easy to hit.
                else -> Box(
                    Modifier.width(32.dp).heightIn(min = 28.dp).clip(RoundedCornerShape(8.dp))
                        .then(if (onToggle != null) Modifier.toggleable(b.checked == true, role = Role.Checkbox) { onToggle() }
                        else Modifier.semantics { contentDescription = if (b.checked == true) "Done" else "To do" }),
                ) {
                    Box(
                        Modifier.padding(top = 4.dp).size(18.dp).clip(RoundedCornerShape(5.dp))
                            .then(if (b.checked == true) Modifier.background(c.live) else Modifier.border(1.5.dp, c.muted, RoundedCornerShape(5.dp))),
                        contentAlignment = Alignment.Center,
                    ) { if (b.checked == true) Glyph(R.drawable.ic_check, c.bg, 12.dp) }
                }
            }
            Text(text(b.spans), style = if (b.checked == true) body.copy(color = c.muted, textDecoration = TextDecoration.LineThrough) else body)
        }
        is MdBlock.Quote -> Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min).clip(RoundedCornerShape(4.dp)).background(c.surface)) {
            Box(Modifier.width(3.dp).fillMaxHeight().background(c.muted))
            Text(text(b.spans), style = body.copy(color = c.muted, fontStyle = FontStyle.Italic), modifier = Modifier.padding(horizontal = 14.dp, vertical = 10.dp))
        }
        is MdBlock.Code -> Text(
            b.text, style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace, color = c.text, lineHeight = 20.sp),
            modifier = Modifier.fillMaxWidth().clip(TileShape).background(c.surface).horizontalScroll(rememberScrollState()).padding(14.dp),
        )
        is MdBlock.Table -> Column(Modifier.fillMaxWidth().clip(TileShape).background(c.surface).horizontalScroll(rememberScrollState()).padding(horizontal = 6.dp, vertical = 4.dp).width(IntrinsicSize.Max)) {
            b.rows.forEachIndexed { i, row ->
                if (i > 0) Box(Modifier.fillMaxWidth().height(1.dp).background(c.line))
                Row {
                    row.forEach { cell ->
                        Text(
                            text(cell), style = MaterialTheme.typography.bodyMedium.copy(color = c.text, fontWeight = if (i == 0) FontWeight.SemiBold else null),
                            modifier = Modifier.width(132.dp).padding(horizontal = 8.dp, vertical = 8.dp),
                        )
                    }
                }
            }
        }
        MdBlock.Rule -> Box(Modifier.fillMaxWidth().padding(vertical = 6.dp).height(1.dp).background(c.line))
        is MdBlock.Image -> Text(text(listOf(MdSpan("🖼 " + b.picture.alt.ifBlank { b.picture.target.substringAfterLast('/') }, link = b.picture))), style = body)
    }
}

/** One line of Markdown (a checklist's step) as styled text; its links call [onLink]. */
@Composable
internal fun inlineMarkdown(text: String, onLink: (MdTarget) -> Unit): AnnotatedString {
    val c = Orbit.colors
    val mark = markColor()
    val link by rememberUpdatedState(onLink)
    return remember(text, c) { annotated(Markdown.inline(text), c.live, c.raised, mark, emptyList()) { link(it) } }
}

private fun annotated(spans: List<MdSpan>, linkColor: Color, codeBg: Color, mark: Color, terms: List<String>, onLink: (MdTarget) -> Unit): AnnotatedString = buildAnnotatedString {
    spans.forEachIndexed { i, s ->
        val style = SpanStyle(
            fontWeight = if (s.bold) FontWeight.SemiBold else null,
            fontStyle = if (s.italic) FontStyle.Italic else null,
            textDecoration = if (s.strike) TextDecoration.LineThrough else null,
            fontFamily = if (s.code) FontFamily.Monospace else null,
            background = if (s.code) codeBg else Color.Unspecified,
        )
        val link = s.link
        if (link == null) withStyle(style) { append(s.text) }
        else withLink(LinkAnnotation.Clickable("l$i", TextLinkStyles(SpanStyle(color = linkColor, fontWeight = FontWeight.Medium))) { onLink(link) }) {
            withStyle(style) { append(s.text) }
        }
    }
    if (terms.isNotEmpty()) {
        val whole = toAnnotatedString().text
        for (r in VaultSearch.matches(whole, terms, max = 40)) addStyle(SpanStyle(background = mark), r.first, r.last + 1)
    }
}
