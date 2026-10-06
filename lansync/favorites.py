"""Stable favorite matching for peers whose network addresses can change."""


def favorite_identifier(address, device):
    device_id=device.get('id') if isinstance(device,dict) else None
    return f'id:{device_id}' if device_id else address


def is_favorite(favorites,address,device,known_ids=None):
    if address in favorites or favorite_identifier(address,device) in favorites: return True
    device_id=device.get('id') if isinstance(device,dict) else None
    return bool(device_id and any(saved in favorites and old_id==device_id
                                  for saved,old_id in (known_ids or {}).items()))
