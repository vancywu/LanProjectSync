import { describe, expect, it } from "vitest";
import { mount } from "@vue/test-utils";
import NetworkPanel from "./NetworkPanel.vue";
import type { State, NetworkAuth } from "./api";

const base: NetworkAuth = {
  enabled: false,
  ssid: "HNPI-STU",
  url: "http://192.168.0.123",
  username: "",
  service: "",
  user_selector: "",
  password_selector: "",
  submit_selector: "",
  has_password: false,
  result: { state: "idle", message: "", checked: 0 },
  schedule: "每天 06:05",
};

function mountWith(network: NetworkAuth) {
  return mount(NetworkPanel, {
    props: { state: { network_auth: network } as unknown as State },
  });
}

describe("NetworkPanel connection mode", () => {
  it("selects wired mode for the legacy empty-SSID profile", () => {
    const wrapper = mountWith({ ...base, ssid: "" });
    const wired = wrapper.find('input[value="wired"]').element as HTMLInputElement;
    expect(wired.checked).toBe(true);
    expect(wrapper.text()).toContain("有线网页认证");
    expect(wrapper.find('input[placeholder="校园 Wi-Fi 名称"]').exists()).toBe(false);
  });

  it("keeps Wi-Fi mode for saved wireless profiles", () => {
    const wrapper = mountWith({ ...base, mode: "wifi" });
    const wifi = wrapper.find('input[value="wifi"]').element as HTMLInputElement;
    expect(wifi.checked).toBe(true);
    expect(wrapper.find('input[placeholder="校园 Wi-Fi 名称"]').exists()).toBe(true);
  });

  it("switches fields when the user picks wired", async () => {
    const wrapper = mountWith({ ...base, mode: "wifi" });
    await wrapper.find('input[value="wired"]').setValue();
    expect(wrapper.find('input[placeholder="校园 Wi-Fi 名称"]').exists()).toBe(false);
    expect(wrapper.text()).toContain("有线网页认证");
  });
});
