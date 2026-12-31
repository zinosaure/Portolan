package io.github.zinosaure.portolan;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.Shader;
import android.view.View;

import androidx.core.graphics.ColorUtils;

/** How full something is: a rounded bar, in the look's warning colour when little is left. */
final class Gauge extends View {
    private final Paint track = new Paint(Paint.ANTI_ALIAS_FLAG), fill = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Path shape = new Path();
    private final int from, to;
    private final float part;

    Gauge(Context context, double part, boolean warning) {
        super(context);
        this.part = (float) Math.max(0, Math.min(1, part));
        track.setColor(Look.color(context, R.attr.look_raised));
        from = Look.color(context, warning ? R.attr.look_warn : R.attr.look_accent);
        float[] hue = new float[3];
        ColorUtils.colorToHSL(from, hue);
        hue[0] = (hue[0] + (warning ? 345 : 45)) % 360;
        hue[1] = Math.min(1, hue[1] + 0.05f);
        hue[2] = Math.min(0.75f, hue[2] + 0.18f);
        to = ColorUtils.HSLToColor(hue);
    }

    @Override
    protected void onSizeChanged(int width, int height, int oldWidth, int oldHeight) {
        shape.reset();
        shape.addRoundRect(0, 0, width, height, height / 2f, height / 2f, Path.Direction.CW);
        fill.setShader(new LinearGradient(0, 0, Math.max(1, width * part), 0, from, to, Shader.TileMode.CLAMP));
    }

    @Override
    protected void onDraw(Canvas canvas) {
        canvas.clipPath(shape);
        canvas.drawRect(0, 0, getWidth(), getHeight(), track);

        if (part > 0) {
            canvas.drawRect(0, 0, Math.max(getWidth() * part, getHeight() / 2f), getHeight(), fill);
        }
    }
}
