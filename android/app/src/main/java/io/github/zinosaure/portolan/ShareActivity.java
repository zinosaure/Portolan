package io.github.zinosaure.portolan;

import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.widget.Toast;

import java.util.ArrayList;
import java.util.List;

/** "Share" from another app: the files go to a folder of the server. */
public final class ShareActivity extends LockedActivity {
    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        getWindow().setBackgroundDrawableResource(android.R.color.transparent); // the look has its own
        setContentView(new android.view.View(this));
    }

    @Override
    void unlocked() {
        List<Uri> uris = new ArrayList<>();

        if (Intent.ACTION_SEND.equals(getIntent().getAction())) {
            uris.add(getIntent().getParcelableExtra(Intent.EXTRA_STREAM));
        } else {
            List<Uri> several = getIntent().getParcelableArrayListExtra(Intent.EXTRA_STREAM);

            if (several != null) {
                uris.addAll(several);
            }
        }
        // Only what another app hands over, never a path into this one.
        uris.removeIf(uri -> uri == null || !"content".equals(uri.getScheme()) || uri.getAuthority() == null
                || uri.getAuthority().startsWith(getPackageName()));
        Server server = new Server(this);

        if (uris.isEmpty() || !server.paired()) {
            Toast.makeText(this, uris.isEmpty() ? R.string.nothing_to_send : R.string.not_paired, Toast.LENGTH_LONG).show();
            finish();

            return;
        }
        Servers.ask(this, R.string.which_server, chosen -> new FolderPicker(this, chosen, folder -> {
            PhoneTransfers.upload(this, uris, folder);
            Toast.makeText(this, getResources().getQuantityString(R.plurals.sending, uris.size(), uris.size()), Toast.LENGTH_LONG).show();
            finish();
        }).withClouds().orElse(this::finish).showRoots(), this::finish);
    }
}
