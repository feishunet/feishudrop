document.addEventListener('DOMContentLoaded', () => {
    const SERVER_URL = '127.0.0.1:8080'; // The server is the same origin, so we can use a relative path
    const CHUNK_SIZE = 1 * 1024 * 1024; // 1MB chunks, same as server
    const CONCURRENT_UPLOADS = 4; // Number of parallel uploads

    const fileInput = document.getElementById('fileInput');
    const uploadButton = document.getElementById('uploadButton');
    const progressBar = document.getElementById('progressBar');
    const progressArea = document.querySelector('.progress-area');
    const statusDiv = document.getElementById('status');
    const fileInfoDiv = document.getElementById('file-info');

    let selectedFile = null;

    fileInput.addEventListener('change', () => {
        selectedFile = fileInput.files[0];
        if (selectedFile) {
            uploadButton.disabled = false;
            fileInfoDiv.textContent = `File: ${selectedFile.name} (${(selectedFile.size / 1024 / 1024).toFixed(2)} MB)`;
        } else {
            uploadButton.disabled = true;
            fileInfoDiv.textContent = 'No file selected';
        }
    });

    uploadButton.addEventListener('click', async () => {
        if (!selectedFile) {
            alert('Please select a file first.');
            return;
        }

        uploadButton.disabled = true;
        progressArea.style.display = 'block';
        statusDiv.textContent = 'Initializing upload...';
        statusDiv.style.color = '#333';
        progressBar.style.width = '0%';
        progressBar.textContent = '0%';

        try {
            // 0. Calculate file hash
            statusDiv.textContent = 'Calculating file hash... (this may take a moment for large files)';
            const fileHash = await calculateFileHash(selectedFile);
            statusDiv.textContent = `File hash: ${fileHash}`;

            // 1. Create a transfer task on the server
            statusDiv.textContent = 'Creating transfer task...';
            const task = await createTask(selectedFile.name, selectedFile.size, fileHash);

            // 2. Slice the file and create chunk upload promises
            const numChunks = Math.ceil(selectedFile.size / CHUNK_SIZE);
            const chunks = [];
            for (let i = 0; i < numChunks; i++) {
                const start = i * CHUNK_SIZE;
                const end = Math.min(start + CHUNK_SIZE, selectedFile.size);
                chunks.push({
                    index: i,
                    data: selectedFile.slice(start, end)
                });
            }

            statusDiv.textContent = `Uploading ${numChunks} chunks...`;

            // 3. Upload chunks concurrently
            let uploadedChunks = 0;
            const chunkQueue = [...chunks];

            const worker = async () => {
                while (chunkQueue.length > 0) {
                    const chunk = chunkQueue.shift();
                    if (chunk) {
                        // For a robust client, add retry logic here
                        await uploadChunk(task.task_id, chunk.index, chunk.data);
                        uploadedChunks++;
                        const progress = Math.round((uploadedChunks / numChunks) * 100);
                        progressBar.style.width = `${progress}%`;
                        progressBar.textContent = `${progress}%`;
                    }
                }
            };

            const workers = [];
            for (let i = 0; i < CONCURRENT_UPLOADS; i++) {
                workers.push(worker());
            }

            await Promise.all(workers);

            statusDiv.textContent = 'Upload complete! Server is merging files.';

            // The server handles merging automatically. We'll show a final success message.
            setTimeout(() => {
                statusDiv.textContent = 'File successfully uploaded!';
                statusDiv.style.color = 'green';
                uploadButton.disabled = false;
            }, 1000);


        } catch (error) {
            console.error('Upload failed:', error);
            statusDiv.textContent = `Upload failed: ${error.message}`;
            statusDiv.style.color = 'red';
            uploadButton.disabled = false;
        }
    });

    async function createTask(fileName, fileSize, fileHash) {
        const response = await fetch(`http://${SERVER_URL}/api/tasks`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({
                file_name: fileName,
                file_size: fileSize,
                file_hash: fileHash,
            }),
        });
        if (!response.ok) {
            const errorBody = await response.text();
            throw new Error(`Failed to create task: ${response.status} ${errorBody}`);
        }
        return response.json();
    }

    async function uploadChunk(taskId, chunkIndex, chunkData) {
        const formData = new FormData();
        formData.append('chunk', chunkData, `chunk_${chunkIndex}`);

        // Note: This simple client does not send the X-Chunk-Hash header.
        // The current server implementation will work, but a production client should include it.
        const response = await fetch(`http://${SERVER_URL}/api/tasks/${taskId}/chunks/${chunkIndex}`, {
            method: 'POST',
            body: formData,
        });

        if (!response.ok) {
            const errorBody = await response.text();
            throw new Error(`Failed to upload chunk ${chunkIndex}: ${response.status} ${errorBody}`);
        }
    }

    function calculateFileHash(file) {
        return new Promise((resolve, reject) => {
            const chunkSize = 2 * 1024 * 1024; // 2MB chunks for hashing
            const chunks = Math.ceil(file.size / chunkSize);
            let currentChunk = 0;
            const spark = new SparkMD5.ArrayBuffer();
            const fileReader = new FileReader();

            fileReader.onload = (e) => {
                spark.append(e.target.result); // Append array buffer
                currentChunk++;

                if (currentChunk < chunks) {
                    loadNext();
                } else {
                    const hash = spark.end();
                    resolve(hash);
                }
            };

            fileReader.onerror = () => {
                reject(new Error("File reading for hashing failed"));
            };

            function loadNext() {
                const start = currentChunk * chunkSize;
                const end = Math.min(start + chunkSize, file.size);
                fileReader.readAsArrayBuffer(file.slice(start, end));
            }

            loadNext();
        });
    }
}); 