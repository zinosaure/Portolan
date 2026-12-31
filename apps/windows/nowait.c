/* A layer of Vulkan that hides one thing the driver says it can do: to tell when a picture is on the screen (VK_KHR_present_wait). There is no
 * screen here, so that the answer never comes once the window has changed its size, and DXVK and VKD3D wait for it forever. */
#include <stdlib.h>
#include <string.h>
#include <vulkan/vk_layer.h>
#include <vulkan/vulkan.h>

/* What follows this layer. It is the same for every instance. */
static PFN_vkGetInstanceProcAddr next_instance;
static PFN_vkGetDeviceProcAddr next_device;
static PFN_vkCreateDevice next_create_device;
static PFN_vkEnumerateDeviceExtensionProperties next_extensions;

/* The loader hands over what follows in a list, and each layer takes its own link off. */
static void *link_of(const void *list, VkStructureType type)
{
    VkLayerInstanceCreateInfo *one = (VkLayerInstanceCreateInfo *)list;

    while (one && (one->sType != type || one->function != VK_LAYER_LINK_INFO)) {
        one = (VkLayerInstanceCreateInfo *)one->pNext;
    }

    return one;
}

static VKAPI_ATTR VkResult VKAPI_CALL create_instance(const VkInstanceCreateInfo *info, const VkAllocationCallbacks *memory, VkInstance *instance)
{
    VkLayerInstanceCreateInfo *link = link_of(info->pNext, VK_STRUCTURE_TYPE_LOADER_INSTANCE_CREATE_INFO);

    if (!link) {
        return VK_ERROR_INITIALIZATION_FAILED;
    }
    next_instance = link->u.pLayerInfo->pfnNextGetInstanceProcAddr;
    link->u.pLayerInfo = link->u.pLayerInfo->pNext;
    VkResult result = ((PFN_vkCreateInstance)next_instance(NULL, "vkCreateInstance"))(info, memory, instance);

    if (result == VK_SUCCESS) {
        next_create_device = (PFN_vkCreateDevice)next_instance(*instance, "vkCreateDevice");
        next_extensions = (PFN_vkEnumerateDeviceExtensionProperties)next_instance(*instance, "vkEnumerateDeviceExtensionProperties");
    }

    return result;
}

static VKAPI_ATTR VkResult VKAPI_CALL create_device(VkPhysicalDevice card, const VkDeviceCreateInfo *info, const VkAllocationCallbacks *memory, VkDevice *device)
{
    VkLayerDeviceCreateInfo *link = link_of(info->pNext, VK_STRUCTURE_TYPE_LOADER_DEVICE_CREATE_INFO);

    if (!link) {
        return VK_ERROR_INITIALIZATION_FAILED;
    }
    next_device = link->u.pLayerInfo->pfnNextGetDeviceProcAddr;
    link->u.pLayerInfo = link->u.pLayerInfo->pNext;

    return next_create_device(card, info, memory, device);
}

static VKAPI_ATTR VkResult VKAPI_CALL extensions(VkPhysicalDevice card, const char *layer, uint32_t *count, VkExtensionProperties *found)
{
    uint32_t all = 0, kept = 0;
    VkResult result = next_extensions(card, layer, &all, NULL);
    VkExtensionProperties *list = calloc(all ? all : 1, sizeof *list);

    if (!list) {
        return VK_ERROR_OUT_OF_HOST_MEMORY;
    }

    if (result == VK_SUCCESS) {
        result = next_extensions(card, layer, &all, list);
    }

    for (uint32_t i = 0; result == VK_SUCCESS && i < all; i++) {
        if (strncmp(list[i].extensionName, "VK_KHR_present_wait", 19)) { /* and its second version */
            list[kept++] = list[i];
        }
    }

    if (result == VK_SUCCESS && found) {
        if (*count < kept) {
            kept = *count;
            result = VK_INCOMPLETE;
        }
        memcpy(found, list, kept * sizeof *list);
    }
    *count = kept;
    free(list);

    return result;
}

static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL device_function(VkDevice device, const char *name)
{
    return strcmp(name, "vkGetDeviceProcAddr") ? next_device(device, name) : (PFN_vkVoidFunction)device_function;
}

static VKAPI_ATTR PFN_vkVoidFunction VKAPI_CALL instance_function(VkInstance instance, const char *name)
{
    static const struct { const char *name; void *ours; } known[] = {
        {"vkGetInstanceProcAddr", instance_function}, {"vkGetDeviceProcAddr", device_function}, {"vkCreateInstance", create_instance},
        {"vkCreateDevice", create_device}, {"vkEnumerateDeviceExtensionProperties", extensions},
    };

    for (size_t i = 0; i < sizeof known / sizeof *known; i++) {
        if (!strcmp(name, known[i].name)) {
            return (PFN_vkVoidFunction)known[i].ours;
        }
    }

    return next_instance ? next_instance(instance, name) : NULL;
}

__attribute__((visibility("default"))) VKAPI_ATTR VkResult VKAPI_CALL vkNegotiateLoaderLayerInterfaceVersion(VkNegotiateLayerInterface *version)
{
    if (version->loaderLayerInterfaceVersion > 2) {
        version->loaderLayerInterfaceVersion = 2;
    }
    version->pfnGetInstanceProcAddr = instance_function;
    version->pfnGetDeviceProcAddr = device_function;
    version->pfnGetPhysicalDeviceProcAddr = NULL;

    return VK_SUCCESS;
}
