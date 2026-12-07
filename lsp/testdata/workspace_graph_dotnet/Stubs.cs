using System;
namespace CitizenFX.Core {
 [AttributeUsage(AttributeTargets.Method)] public sealed class EventHandlerAttribute : Attribute { public EventHandlerAttribute(string name) {} }
 public class BaseScript { public static void TriggerServerEvent(string name, params object[] args) {} public static void TriggerEvent(string name, params object[] args) {} }
}
namespace CitizenFX.Core.Native {
 public static class API {
  public static bool StartResource(string name) { return true; }
  public static bool StopResource(string name) { return true; }
  public static string GetResourceState(string name) { return ""; }
  public static string GetResourcePath(string name) { return ""; }
  public static void SetConvar(string name, string value) {}
  public static void SetConvarReplicated(string name, string value) {}
  public static string GetConvar(string name, string value) { return value; }
  public static int GetConvarInt(string name, int value) { return value; }
  public static bool GetConvarBool(string name, bool value) { return value; }
  public static float GetConvarFloat(string name, float value) { return value; }
  public static string LoadResourceFile(string name, string file) { return ""; }
  public static int GetNumResourceMetadata(string name, string key) { return 0; }
  public static string GetResourceMetadata(string name, string key, int index) { return ""; }
 }
}
namespace Other { public static class API { public static void SetConvar(string name, string value) {} public static bool StartResource(string name) { return true; } } }
