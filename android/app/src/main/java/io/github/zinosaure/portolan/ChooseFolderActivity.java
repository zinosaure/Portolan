package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.widget.Toast;

/** Nothing to see: it opens Android's screen to choose a folder, and takes the answer for whoever asked. */
public final class ChooseFolderActivity extends Activity {
    private static Runnable then; // of the last one that asked

    static void open(Context context, Runnable chosen) {
        then = chosen;
        context.startActivity(new Intent(context, ChooseFolderActivity.class));
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);

        if (state != null) {
            return; // it is open already
        }

        try {
            startActivityForResult(PhoneFolder.picker(this), 0);
        } catch (ActivityNotFoundException e) {
            Toast.makeText(this, R.string.no_app, Toast.LENGTH_LONG).show();
            finish();
        }
    }

    @Override
    protected void onActivityResult(int request, int outcome, Intent data) {
        super.onActivityResult(request, outcome, data);

        if (outcome == RESULT_OK && data != null && data.getData() != null) {
            PhoneFolder.keep(this, data.getData());

            if (then != null) {
                then.run();
            }
        }
        then = null;
        finish();
    }
}
