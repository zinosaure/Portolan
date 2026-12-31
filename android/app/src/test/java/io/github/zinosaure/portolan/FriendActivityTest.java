package io.github.zinosaure.portolan;

import static org.junit.Assert.assertArrayEquals;
import static org.junit.Assert.assertNull;

import org.junit.Test;

public class FriendActivityTest {
    @Test
    public void messageOfAFriend() {
        String[] wanted = {"https://portolan.example.com", "012 345"};
        assertArrayEquals(wanted, FriendActivity.sorted("Here are some folders of mine.\n\nAddress: https://portolan.example.com\nCode: 012 345\n\nGood until 18:24."));
        assertArrayEquals(wanted, FriendActivity.sorted("Adresse : https://portolan.example.com.\nCode : 012345"));
        assertArrayEquals(new String[]{"http://192.0.2.10:123456", "654 321"}, FriendActivity.sorted("http://192.0.2.10:123456 654321"));
        assertNull(FriendActivity.sorted("https://portolan.example.com"));
        assertNull(FriendActivity.sorted("Code : 012 345"));
        assertNull(FriendActivity.sorted("https://portolan.example.com 1234567"));
    }
}
