package io.github.zinosaure.portolan;

import android.Manifest;
import android.annotation.SuppressLint;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.ImageFormat;
import android.graphics.Matrix;
import android.graphics.RectF;
import android.graphics.SurfaceTexture;
import android.hardware.camera2.CameraAccessException;
import android.hardware.camera2.CameraCaptureSession;
import android.hardware.camera2.CameraCharacteristics;
import android.hardware.camera2.CameraDevice;
import android.hardware.camera2.CameraManager;
import android.hardware.camera2.CaptureRequest;
import android.hardware.camera2.params.OutputConfiguration;
import android.hardware.camera2.params.SessionConfiguration;
import android.media.Image;
import android.media.ImageReader;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.HandlerThread;
import android.util.Log;
import android.util.Size;
import android.view.Gravity;
import android.view.Surface;
import android.view.TextureView;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;

import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.PlanarYUVLuminanceSource;
import com.google.zxing.ReaderException;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;

import java.nio.ByteBuffer;
import java.util.List;
import java.util.Map;

/** Reads the code shown by the server, with the phone's own camera: no picture is kept or leaves the phone. */
public final class ScanActivity extends BaseActivity {
    private static final String TAG = "PortolanScan";
    private static final int WIDTH = 1280, HEIGHT = 720; // every camera has it, and it is enough for our codes

    private HandlerThread thread;
    private Handler background;
    private TextureView view;
    private CameraDevice camera;
    private ImageReader reader;
    private Size size;
    private boolean asked, found;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        asked = state != null;
        view = new TextureView(this);
        view.setSurfaceTextureListener(new TextureView.SurfaceTextureListener() {
            @Override
            public void onSurfaceTextureAvailable(SurfaceTexture texture, int width, int height) {
                open();
            }

            @Override
            public void onSurfaceTextureSizeChanged(SurfaceTexture texture, int width, int height) {
                fit();
            }

            @Override
            public boolean onSurfaceTextureDestroyed(SurfaceTexture texture) {
                return true;
            }

            @Override
            public void onSurfaceTextureUpdated(SurfaceTexture texture) {
            }
        });
        TextView how = Ui.text(this, getString(R.string.scan_how), 15, R.attr.look_muted, 400);
        how.setGravity(Gravity.CENTER);
        how.setPadding(Ui.dp(this, 24), Ui.dp(this, 16), Ui.dp(this, 24), Ui.dp(this, 14));
        FrameLayout frame = new FrameLayout(this);
        frame.setBackground(Ui.rounded(this, Look.color(this, R.attr.look_raised), Ui.dp(this, 24)));
        frame.setClipToOutline(true);
        frame.addView(view);
        LinearLayout root = Ui.column(this);
        root.setFitsSystemWindows(true);
        root.addView(new Ui.Header(this, getString(R.string.scan_instead)));
        LinearLayout.LayoutParams wide = new LinearLayout.LayoutParams(-1, 0, 1);
        wide.leftMargin = wide.rightMargin = Ui.dp(this, 16);
        root.addView(frame, wide);
        root.addView(how);
        setContentView(root);
    }

    @Override
    protected void onStart() {
        super.onStart();
        thread = new HandlerThread("scan");
        thread.start();
        background = new Handler(thread.getLooper());

        if (checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED) {
            open();
        } else if (!asked) {
            asked = true;
            requestPermissions(new String[]{Manifest.permission.CAMERA}, 0);
        }
    }

    @Override
    public void onRequestPermissionsResult(int request, String[] permissions, int[] results) {
        if (results.length > 0 && results[0] == PackageManager.PERMISSION_GRANTED) {
            open();
        } else {
            giveUp();
        }
    }

    @Override
    protected void onStop() {
        super.onStop();

        if (camera != null) {
            camera.close();
        }

        if (reader != null) {
            reader.close();
        }
        camera = null;
        reader = null;
        thread.quitSafely();
    }

    /** Called when the permission, then the surface, are there: whichever comes last. */
    @SuppressLint("MissingPermission") // looked at first
    private void open() {
        if (camera != null || reader != null || !view.isAvailable() || isFinishing()
                || checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED) {
            return;
        }
        CameraManager manager = getSystemService(CameraManager.class);

        try {
            String chosen = null;

            for (String id : manager.getCameraIdList()) {
                Integer facing = manager.getCameraCharacteristics(id).get(CameraCharacteristics.LENS_FACING);

                if (chosen == null || facing != null && facing == CameraCharacteristics.LENS_FACING_BACK) {
                    chosen = id;
                }

                if (facing != null && facing == CameraCharacteristics.LENS_FACING_BACK) {
                    break;
                }
            }

            if (chosen == null) {
                giveUp();

                return;
            }
            size = new Size(WIDTH, HEIGHT);
            view.getSurfaceTexture().setDefaultBufferSize(WIDTH, HEIGHT);
            fit();
            reader = ImageReader.newInstance(WIDTH, HEIGHT, ImageFormat.YUV_420_888, 2);
            reader.setOnImageAvailableListener(this::read, background);
            manager.openCamera(chosen, new CameraDevice.StateCallback() {
                @Override
                public void onOpened(CameraDevice device) {
                    if (reader == null) { // left meanwhile
                        device.close();

                        return;
                    }
                    camera = device;
                    show();
                }

                @Override
                public void onDisconnected(CameraDevice device) {
                    device.close();
                }

                @Override
                public void onError(CameraDevice device, int error) {
                    Log.w(TAG, "camera error " + error);
                    device.close();
                }
            }, null);
        } catch (CameraAccessException | IllegalArgumentException e) {
            Log.w(TAG, "no camera", e);
            giveUp();
        }
    }

    private void show() {
        Surface screen = new Surface(view.getSurfaceTexture()), pixels = reader.getSurface();
        CameraDevice device = camera;

        try {
            CaptureRequest.Builder request = device.createCaptureRequest(CameraDevice.TEMPLATE_PREVIEW);
            request.addTarget(screen);
            request.addTarget(pixels);
            request.set(CaptureRequest.CONTROL_AF_MODE, CaptureRequest.CONTROL_AF_MODE_CONTINUOUS_PICTURE);
            device.createCaptureSession(new SessionConfiguration(SessionConfiguration.SESSION_REGULAR,
                    List.of(new OutputConfiguration(screen), new OutputConfiguration(pixels)), getMainExecutor(), new CameraCaptureSession.StateCallback() {
                @Override
                public void onConfigured(CameraCaptureSession session) {
                    if (camera != device) {
                        return;
                    }

                    try {
                        session.setRepeatingRequest(request.build(), null, null);
                    } catch (CameraAccessException | IllegalStateException e) {
                        Log.w(TAG, "camera lost", e);
                    }
                }

                @Override
                public void onConfigureFailed(CameraCaptureSession session) {
                    Log.w(TAG, "camera not configured");
                }
            }));
        } catch (CameraAccessException | IllegalStateException e) {
            Log.w(TAG, "camera lost", e);
        }
    }

    /** Fills the frame without stretching the picture, whichever way the phone is held. */
    private void fit() {
        if (size == null || view.getWidth() == 0) {
            return;
        }
        int turned = getDisplay().getRotation();
        float width = view.getWidth(), height = view.getHeight(), x = width / 2, y = height / 2;
        RectF picture = new RectF(0, 0, size.getHeight(), size.getWidth()); // held upright
        picture.offset(x - picture.centerX(), y - picture.centerY());
        Matrix matrix = new Matrix();
        matrix.setRectToRect(new RectF(0, 0, width, height), picture, Matrix.ScaleToFit.FILL);
        boolean lying = turned == Surface.ROTATION_90 || turned == Surface.ROTATION_270;
        float scale = lying ? Math.max(width / size.getWidth(), height / size.getHeight()) : Math.max(width / size.getHeight(), height / size.getWidth());
        matrix.postScale(scale, scale, x, y);

        if (turned != Surface.ROTATION_0) {
            matrix.postRotate(-90 * turned, x, y);
        }
        view.setTransform(matrix);
    }

    /** On the background thread, for each picture. */
    private void read(ImageReader from) {
        String text;

        try (Image image = from.acquireLatestImage()) {
            if (image == null) {
                return;
            }
            Image.Plane light = image.getPlanes()[0];
            ByteBuffer buffer = light.getBuffer();
            byte[] pixels = new byte[buffer.remaining()];
            buffer.get(pixels);
            text = decode(pixels, light.getRowStride(), image.getWidth(), image.getHeight());
        } catch (IllegalStateException e) { // closed meanwhile
            return;
        }

        if (text != null && text.startsWith(Pairing.SCHEME + ":")) {
            runOnUiThread(() -> go(Uri.parse(text)));
        }
    }

    private static String decode(byte[] pixels, int stride, int width, int height) {
        try {
            return new QRCodeReader().decode(new BinaryBitmap(new HybridBinarizer(
                    new PlanarYUVLuminanceSource(pixels, stride, height, 0, 0, width, height, false))), Map.of(DecodeHintType.TRY_HARDER, true)).getText();
        } catch (ReaderException e) { // nothing there yet
            return null;
        }
    }

    /** Back to the form: everything can be typed. */
    private void giveUp() {
        if (!isFinishing()) {
            Toast.makeText(this, R.string.no_camera, Toast.LENGTH_LONG).show();
            finish();
        }
    }

    /** The form shows what was read before anything is sent. */
    private void go(Uri link) {
        if (found) {
            return;
        }
        found = true;
        startActivity(new Intent(this, PairActivity.class).setData(link).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP));
        finish();
    }
}
