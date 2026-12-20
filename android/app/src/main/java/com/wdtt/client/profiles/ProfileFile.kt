package com.wdtt.client

import android.content.ContentResolver
import android.graphics.ImageDecoder
import android.net.Uri
import com.google.zxing.BinaryBitmap
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader

/** Called on the IO dispatcher. Only the selected document is read. */
internal fun ContentResolver.readProfileFile(uri: Uri): String {
    if (getType(uri)?.startsWith("image/") != true) {
        return requireNotNull(openInputStream(uri)).use { it.readProfileText() }
    }

    val source = ImageDecoder.createSource(this, uri)
    val bitmap = ImageDecoder.decodeBitmap(source) { decoder, info, _ ->
        decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
        val longest = maxOf(info.size.width, info.size.height)
        if (longest > 2048) decoder.setTargetSampleSize((longest - 1) / 2048 + 1)
    }
    try {
        val width = bitmap.width
        val height = bitmap.height
        val pixels = IntArray(width * height)
        bitmap.getPixels(pixels, 0, width, 0, 0, width, height)
        val luminance = RGBLuminanceSource(width, height, pixels)
        val reader = QRCodeReader()
        return reader.decode(BinaryBitmap(HybridBinarizer(luminance))).text
    } finally {
        bitmap.recycle()
    }
}
