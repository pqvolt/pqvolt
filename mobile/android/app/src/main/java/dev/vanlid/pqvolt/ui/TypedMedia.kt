package dev.vanlid.pqvolt.ui

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import java.io.ByteArrayOutputStream
import java.io.InputStream

/** Reads at most [max] bytes of [input]; more than that is an error naming the limit (never a partial read). */
fun readCapped(input: InputStream, max: Int, what: String = "file"): ByteArray {
    val out = ByteArrayOutputStream(minOf(max, 64 * 1024))
    val buf = ByteArray(16 * 1024)
    var total = 0
    while (true) {
        val n = input.read(buf)
        if (n < 0) break
        total += n
        if (total > max) throw IllegalArgumentException("the $what is larger than ${max / (1024 * 1024)} MB")
        out.write(buf, 0, n)
    }
    return out.toByteArray()
}

/** Reads a document the user picked (Storage Access Framework); null when the provider gives no stream. */
fun readPicked(context: Context, uri: Uri, max: Int, what: String): ByteArray {
    val stream = context.contentResolver.openInputStream(uri) ?: throw IllegalStateException("the $what could not be opened")
    return stream.use { readCapped(it, max, what) }
}

/** Writes [bytes] to the document the user chose (Storage Access Framework). */
fun writePicked(context: Context, uri: Uri, bytes: ByteArray) {
    val stream = context.contentResolver.openOutputStream(uri, "wt") ?: throw IllegalStateException("the destination could not be opened")
    stream.use { it.write(bytes) }
}

/**
 * IC4: the own image of an OTP entry. Any picture the phone can decode becomes a PNG of at most [MAX_SIDE] px on its
 * longer side and at most [MAX_BYTES] bytes (Go checks the size again): halved-in-steps decoding first (a photo is
 * never fully decoded), then the side shrinks until the PNG is small enough.
 */
object OtpImage {
    const val MAX_SIDE = 128
    const val MAX_BYTES = 16 * 1024
    private const val MIN_SIDE = 16

    fun scaleToPng(source: ByteArray): ByteArray {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(source, 0, source.size, bounds)
        if (bounds.outWidth <= 0 || bounds.outHeight <= 0) throw IllegalArgumentException("this is not a picture the phone can read")
        var sample = 1
        while (bounds.outWidth / (sample * 2) >= MAX_SIDE && bounds.outHeight / (sample * 2) >= MAX_SIDE) sample *= 2
        val bmp = BitmapFactory.decodeByteArray(source, 0, source.size, BitmapFactory.Options().apply { inSampleSize = sample })
            ?: throw IllegalArgumentException("this is not a picture the phone can read")
        var side = MAX_SIDE
        while (side >= MIN_SIDE) {
            val scale = minOf(side.toFloat() / bmp.width, side.toFloat() / bmp.height, 1f)
            val w = maxOf(1, (bmp.width * scale).toInt())
            val h = maxOf(1, (bmp.height * scale).toInt())
            val scaled = if (w == bmp.width && h == bmp.height) bmp else Bitmap.createScaledBitmap(bmp, w, h, true)
            val out = ByteArrayOutputStream()
            scaled.compress(Bitmap.CompressFormat.PNG, 100, out)
            val png = out.toByteArray()
            if (png.size <= MAX_BYTES) return png
            side = side * 3 / 4
        }
        throw IllegalArgumentException("this picture does not fit in 16 KB, even scaled down: choose a simpler image")
    }
}

/**
 * An OTP entry's icon: its PNG when Go gave one, else the [letter] on a round tile. [description] is for TalkBack
 * (never the account's seed or code).
 */
@Composable
fun IconTile(png: ByteArray?, letter: String, size: Dp, description: String, modifier: Modifier = Modifier) {
    val bitmap = remember(png) { png?.takeIf { it.isNotEmpty() }?.let { runCatching { BitmapFactory.decodeByteArray(it, 0, it.size) }.getOrNull() } }
    val base = modifier.size(size).semantics { contentDescription = description }
    if (bitmap != null) {
        Image(bitmap.asImageBitmap(), contentDescription = null, modifier = base.clip(RoundedCornerShape(8.dp)))
    } else {
        Box(base.clip(CircleShape).background(MaterialTheme.colorScheme.primaryContainer), contentAlignment = Alignment.Center) {
            Text(letter.take(1).uppercase().ifEmpty { "?" }, color = MaterialTheme.colorScheme.onPrimaryContainer, style = MaterialTheme.typography.titleMedium)
        }
    }
}
