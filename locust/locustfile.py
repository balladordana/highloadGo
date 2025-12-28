from locust import HttpUser, task
import random, time

class User(HttpUser):
    @task
    def send(self):
        rps = random.uniform(100, 500)  # значение по умолчанию
        if random.random() < 0.05:
            rps = random.uniform(2000, 3000)  # редкая "скачковая" нагрузка

        self.client.post("/ingest", json={
            "timestamp": int(time.time()),
            "cpu": random.uniform(10, 80),
            "rps": rps
        })
