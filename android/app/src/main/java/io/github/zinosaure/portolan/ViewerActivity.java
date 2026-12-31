package io.github.zinosaure.portolan;

import android.content.Context;
import android.graphics.ImageDecoder;
import android.graphics.Matrix;
import android.graphics.RectF;
import android.graphics.drawable.AnimatedImageDrawable;
import android.graphics.drawable.Drawable;
import android.os.Bundle;
import android.util.Log;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.ScaleGestureDetector;
import android.view.GestureDetector;
import android.view.View;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONException;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;

/** An image or a text of the server. */
public final class ViewerActivity extends LockedActivity {
    private static final String TAG = "PortolanViewer";
    private static final int MAX_IMAGE = 64 << 20, MAX_TEXT = 1 << 20, MAX_SIDE = 4096;

    private FrameLayout content;
    private RemoteFile file;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        file = RemoteFile.from(getIntent());
        content = new FrameLayout(this);
        content.setFitsSystemWindows(true);
        setContentView(content);
        say(getString(R.string.loading));
    }

    private void say(String text) {
        TextView view = new TextView(this);
        view.setText(text);
        view.setGravity(Gravity.CENTER);
        show(view);
    }

    private void show(View view) {
        content.removeAllViews();
        content.addView(view, new FrameLayout.LayoutParams(-1, -1));
    }

    @Override
    void unlocked() {
        boolean image = file.kind() == RemoteFile.Kind.IMAGE;
        Server server = Server.of(this, file.server());
        new Thread(() -> {
            try {
                byte[] data = load(server, image ? MAX_IMAGE : MAX_TEXT, !image);

                if (image) {
                    Drawable picture = ImageDecoder.decodeDrawable(ImageDecoder.createSource(ByteBuffer.wrap(data)), (decoder, info, source) -> {
                        int side = Math.max(info.getSize().getWidth(), info.getSize().getHeight());

                        if (side > MAX_SIDE) {
                            decoder.setTargetSampleSize((side + MAX_SIDE - 1) / MAX_SIDE);
                        }
                    });
                    runOnUiThread(() -> showImage(picture));
                } else {
                    String text = new String(data, StandardCharsets.UTF_8);
                    runOnUiThread(() -> showText(text, file.size() > data.length));
                }
            } catch (IOException e) {
                Log.w(TAG, "not shown", e);
                String message = e instanceof Server.Refusal ? e.getMessage() : getString(R.string.not_readable);
                runOnUiThread(() -> say(message));
            }
        }).start();
    }

    private byte[] load(Server server, int limit, boolean startOnly) throws IOException {
        ByteArrayOutputStream all = new ByteArrayOutputStream();

        try {
            for (long size = 1; all.size() < Math.min(size, limit); ) {
                Server.Piece piece = server.readNow("read", file.json().put("offset", all.size())
                        .put("limit", Math.min(4 << 20, limit - all.size())));
                size = piece.about().optLong("size");

                if (size > limit && !startOnly) {
                    throw new Server.Refusal(getString(R.string.too_big));
                }

                if (piece.bytes().length == 0) {
                    break;
                }
                all.write(piece.bytes());
            }
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }

        return all.toByteArray();
    }

    private void showText(String text, boolean cut) {
        TextView view = new TextView(this);
        view.setText(cut ? text + "\n\n" + getString(R.string.text_cut) : text);
        view.setTextIsSelectable(true);
        int margin = Ui.dp(this, 16);
        view.setPadding(margin, margin, margin, margin);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(view);
        show(scroll);
    }

    private void showImage(Drawable picture) {
        ZoomView view = new ZoomView(this);
        view.setImageDrawable(picture);
        view.setContentDescription(file.name());
        show(view);

        if (picture instanceof AnimatedImageDrawable animated) {
            animated.start();
        }
    }

    /** Pinch to zoom, drag to move, double tap to go back. */
    private static final class ZoomView extends ImageView {
        private final Matrix fitted = new Matrix(), matrix = new Matrix();
        private final ScaleGestureDetector pinch;
        private final GestureDetector drag;

        ZoomView(Context context) {
            super(context);
            setScaleType(ScaleType.MATRIX);
            pinch = new ScaleGestureDetector(context, new ScaleGestureDetector.SimpleOnScaleGestureListener() {
                @Override
                public boolean onScale(ScaleGestureDetector detector) {
                    matrix.postScale(detector.getScaleFactor(), detector.getScaleFactor(), detector.getFocusX(), detector.getFocusY());
                    settle();

                    return true;
                }
            });
            drag = new GestureDetector(context, new GestureDetector.SimpleOnGestureListener() {
                @Override
                public boolean onScroll(MotionEvent from, MotionEvent to, float x, float y) {
                    matrix.postTranslate(-x, -y);
                    settle();

                    return true;
                }

                @Override
                public boolean onDoubleTap(MotionEvent event) {
                    matrix.set(fitted);
                    settle();

                    return true;
                }
            });
        }

        @Override
        protected void onSizeChanged(int width, int height, int oldWidth, int oldHeight) {
            if (getDrawable() == null) {
                return;
            }
            fitted.setRectToRect(new RectF(0, 0, getDrawable().getIntrinsicWidth(), getDrawable().getIntrinsicHeight()),
                    new RectF(0, 0, width, height), Matrix.ScaleToFit.CENTER);
            matrix.set(fitted);
            setImageMatrix(matrix);
        }

        /** Never smaller than the screen, never lost beside it. */
        private void settle() {
            float[] now = new float[9], least = new float[9];
            matrix.getValues(now);
            fitted.getValues(least);

            if (now[Matrix.MSCALE_X] < least[Matrix.MSCALE_X]) {
                matrix.set(fitted);
            }
            RectF box = new RectF(0, 0, getDrawable().getIntrinsicWidth(), getDrawable().getIntrinsicHeight());
            matrix.mapRect(box);
            matrix.postTranslate(inside(box.left, box.right, getWidth()), inside(box.top, box.bottom, getHeight()));
            setImageMatrix(matrix);
        }

        private static float inside(float from, float to, float room) {
            if (to - from <= room) {
                return (room - from - to) / 2;
            }

            return from > 0 ? -from : to < room ? room - to : 0;
        }

        @Override
        public boolean onTouchEvent(MotionEvent event) {
            pinch.onTouchEvent(event);

            if (!pinch.isInProgress()) {
                drag.onTouchEvent(event);
            }

            return true;
        }
    }
}
