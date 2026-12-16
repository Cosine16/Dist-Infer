package org.rk3566.fieldnet;

import junit.framework.TestCase;
import org.json.JSONObject;

public final class ConfigTest extends TestCase {
    public void testDefaultsRoundTrip() throws Exception {
        JSONObject settings = Config.parse(Config.defaults().toString());
        assertEquals(45, settings.getInt("dhcpWaitSeconds"));
        assertEquals(300, settings.getInt("hotspotIdleSeconds"));
    }

    public void testCustomWait() throws Exception {
        String input = Config.defaults().put("dhcpWaitSeconds", 60).toString();
        assertEquals(60, Config.parse(input).getInt("dhcpWaitSeconds"));
    }

    public void testOverlappingNetworksRejected() throws Exception {
        String input = Config.defaults().put("fallbackCidr", "192.168.86.2/24").toString();
        try {
            Config.parse(input);
            fail("Overlapping networks accepted");
        } catch (IllegalArgumentException expected) {
            assertEquals("Configured subnets overlap", expected.getMessage());
        }
    }
}
