using System;
public class Fixture : CitizenFX.Core.BaseScript {
 public object field;
 public static string shared;
 [CitizenFX.Core.EventHandler("fixture:receive")] public void Receive() {}
 static void Use(string label, bool value) {}
 public void Send(string dynamicName) {
  TriggerServerEvent("fixture:send", 42);
  TriggerEvent("fixture:local");
  TriggerEvent("fixture:other-array", Array.Empty<string>());
  TriggerServerEvent("fixture:stringarg", "payload", 123, "payload:second");
  TriggerServerEvent("fixture:fields", field, shared);
  TriggerEvent(dynamicName, field);
  TriggerEvent(dynamicName, "payload:dynamic");
  CitizenFX.Core.Native.API.StartResource("fixture:resource");
  CitizenFX.Core.Native.API.GetResourceState("fixture:state");
  CitizenFX.Core.Native.API.StartResource(dynamicName);
  Other.API.StartResource("fixture:fake");
  CitizenFX.Core.Native.API.LoadResourceFile("fixture:files", "config.json");
  CitizenFX.Core.Native.API.GetNumResourceMetadata("fixture:meta", "key");
  CitizenFX.Core.Native.API.GetResourceMetadata("fixture:metadata", "key", 0);
  CitizenFX.Core.Native.API.LoadResourceFile(dynamicName, "fixture:not-target");
  CitizenFX.Core.Native.API.SetConvar("fixture:compiled", "x");
  CitizenFX.Core.Native.API.GetConvar("fixture:lua", "fallback");
  CitizenFX.Core.Native.API.GetConvarInt("fixture:num", 0);
  CitizenFX.Core.Native.API.GetConvarBool("fixture:bool", false);
  CitizenFX.Core.Native.API.GetConvarFloat("fixture:float", 1.25f);
  CitizenFX.Core.Native.API.SetConvar(dynamicName, "fixture:notconvar");
  Other.API.SetConvar("fixture:fakeconvar", "x");
  Use("unrelated", CitizenFX.Core.Native.API.StartResource("fixture:nested"));
 }
}
