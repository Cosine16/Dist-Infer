package org.rk3566.fieldnet;

import android.app.*;
import android.content.Intent;
import android.graphics.Typeface;
import android.os.Bundle;
import android.view.*;
import android.widget.*;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

public final class Settings extends Activity {
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final EditText[] fields = new EditText[Config.KEYS.length];
    private TextView status, feedback;
    private Button save, reload;
    private JSONObject loaded;
    private String pending;
    private static final String[] LABELS = {"", "", "有线接口", "Wi-Fi 接口", "有线备用地址 / 前缀",
        "热点网关 / 前缀", "热点名称", "DHCP 等待（秒）", "热点空闲（秒）", "Wi-Fi 重试（秒）", "故障确认（秒）"};

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);
        ScrollView scroll = new ScrollView(this);
        LinearLayout layout = new LinearLayout(this);
        layout.setOrientation(LinearLayout.VERTICAL);
        int pad = Math.round(16 * getResources().getDisplayMetrics().density);
        layout.setPadding(pad, pad, pad, pad);
        scroll.addView(layout);
        setContentView(scroll);
        status = new TextView(this);
        status.setTypeface(Typeface.MONOSPACE);
        status.setTextIsSelectable(true);
        layout.addView(status);
        Button refresh = button(layout, "刷新状态");
        refresh.setOnClickListener(v -> refreshStatus());
        for (int i = 2; i < fields.length; i++) {
            TextView label = new TextView(this);
            label.setText(LABELS[i]);
            layout.addView(label);
            EditText edit = new EditText(this);
            fields[i] = edit;
            edit.setSingleLine(true);
            edit.setId(View.generateViewId());
            label.setLabelFor(edit.getId());
            edit.setInputType(i >= 7 ? android.text.InputType.TYPE_CLASS_NUMBER :
                    android.text.InputType.TYPE_CLASS_TEXT | android.text.InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS);
            layout.addView(edit);
        }
        feedback = new TextView(this);
        feedback.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        layout.addView(feedback);
        reload = button(layout, "重新读取配置");
        reload.setOnClickListener(v -> load());
        save = button(layout, "验证身份并保存");
        save.setOnClickListener(v -> confirm());
        load();
        refreshStatus();
    }

    private Button button(LinearLayout layout, String text) {
        Button button = new Button(this);
        button.setText(text);
        layout.addView(button);
        return button;
    }

    private void refreshStatus() {
        worker.execute(() -> {
            String summary;
            try {
                JSONObject s = Broker.transact("status", "");
                String[] keys = {"mode","ethernetCarrier","ethernetAddress","wifiAddress","wifiFrequencyMHz",
                        "hotspotActive","hotspotAddress","sshListening","sessionState","reason","appliedRevision"};
                String[] labels = {"模式","有线载波","有线地址","无线地址","无线频率 MHz","热点启用","热点地址",
                        "SSH 监听","会话","最近恢复原因","已应用版本"};
                StringBuilder text = new StringBuilder();
                for (int i = 0; i < keys.length; i++) text.append(labels[i]).append("  ").append(s.optString(keys[i], "未知")).append('\n');
                summary = text.toString().trim();
            } catch (Exception e) { summary = "状态读取失败 · " + Broker.message(e); }
            String value = summary;
            runOnUiThread(() -> status.setText(value));
        });
    }

    private void show(JSONObject result) {
        loaded = result;
        for (int i = 2; i < fields.length; i++) fields[i].setText(result.optString(Config.KEYS[i]));
        feedback.setText("已保存配置版本 " + result.optInt("revision") + "。生效版本见上方状态。");
        reload.setEnabled(true);
        save.setEnabled(true);
    }

    private void fetch(String op, String input) {
        save.setEnabled(false);
        reload.setEnabled(false);
        worker.execute(() -> {
            try {
                JSONObject result = Broker.transact(op, input);
                runOnUiThread(() -> show(result));
            } catch (Exception e) {
                runOnUiThread(() -> {
                    feedback.setText("操作失败 · " + Broker.message(e));
                    reload.setEnabled(true);
                    save.setEnabled(loaded != null);
                });
            }
        });
    }

    private void load() { fetch("get", ""); }

    private void confirm() {
        try {
            JSONObject draft = new JSONObject(loaded.toString());
            for (int i = 2; i < fields.length; i++) {
                String value = fields[i].getText().toString();
                if (i >= 7) draft.put(Config.KEYS[i], Integer.parseInt(value));
                else draft.put(Config.KEYS[i], value);
            }
            String candidate = Config.parse(draft.toString()).toString();
            KeyguardManager manager = (KeyguardManager)getSystemService(KEYGUARD_SERVICE);
            Intent challenge = manager.createConfirmDeviceCredentialIntent("保存现场网络配置", "请输入本机锁屏凭据");
            Config.require(challenge != null, "请先设置本机锁屏凭据，或使用 SSH 管理端");
            pending = candidate;
            startActivityForResult(challenge, 40);
        } catch (Exception e) { feedback.setText(Broker.message(e)); }
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == 40 && result == RESULT_OK && pending != null) fetch("put", pending);
        pending = null;
    }

    @Override protected void onDestroy() {
        worker.shutdownNow();
        super.onDestroy();
    }
}
